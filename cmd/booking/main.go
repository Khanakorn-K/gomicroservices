package main

import (
	"context"
	"encoding/json"
	"gomicroservice/cmd/initializer"
	catalogpb "gomicroservice/proto"
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	amqp "github.com/rabbitmq/amqp091-go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	initializer.LoadEnv()
	pool := initializer.ConnectDB()
	defer pool.Close()
	conn, err := grpc.NewClient("localhost:50051", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	catalogClient := catalogpb.NewCatalogServiceClient(conn)
	//Booking Service ขอเชื่อมต่อไปหา RabbitMQ ที่ localhost:5672
	ampCon, err := amqp.Dial("amqp://homefix:homefix@localhost:5672/")
	if err != nil {
		log.Fatal("ampConError : ", err)
	}
	defer ampCon.Close()
	ch, err := ampCon.Channel()
	if err != nil {
		log.Fatal("ch Error : ", err)
	}
	defer ch.Close()
	_, err = ch.QueueDeclare("booking.created", true, false, false, false, nil)
	if err != nil {
		log.Fatal(err)
	}
	app := fiber.New()
	app.Use(cors.New())

	app.Get("/bookings", func(c fiber.Ctx) error {
		rows, err := pool.Query(c.Context(),
			`SELECT id, service_id, customer_name, status, create_at
		 FROM bookings
		 ORDER BY id`,
		)
		if err != nil {
			log.Printf("query bookings: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}
		defer rows.Close()

		list := []booking{}
		for rows.Next() {
			var b booking
			if err := rows.Scan(&b.ID, &b.ServiceID, &b.CustomerName, &b.Status, &b.CreateAt); err != nil {
				log.Printf("scan booking: %v", err)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "database error",
				})
			}
			list = append(list, b)
		}

		if err := rows.Err(); err != nil {
			log.Printf("iterate bookings: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		return c.JSON(list)
	})

	app.Post("/booking", func(c fiber.Ctx) error {
		var body bookingRequest
		if err := c.Bind().Body(&body); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid request body",
			})
		}

		if body.ServiceID <= 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "service_id must be greater than 0",
			})
		}

		customerName := strings.TrimSpace(body.CustomerName)
		if customerName == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "customer_name is required",
			})
		}

		customerName = body.CustomerName
		if customerName == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "customer_name is required",
			})
		}

		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		resp, err := catalogClient.CheckServiceExists(ctx, &catalogpb.CheckServiceRequest{
			ServiceId: body.ServiceID,
		})
		if err != nil {
			log.Printf("CheckServiceExists: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "catalog service unavailable",
			})
		}
		if !resp.GetExists() {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "service not found",
			})
		}

		var b booking
		err = pool.QueryRow(ctx,
			`INSERT INTO bookings (service_id, customer_name)
		 VALUES ($1, $2)
		 RETURNING id, service_id, customer_name, status, create_at`,
			body.ServiceID, customerName,
		).Scan(&b.ID, &b.ServiceID, &b.CustomerName, &b.Status, &b.CreateAt)
		paylaod, err := json.Marshal(bookingCreated{
			BookingID:    b.ID,
			ServiceID:    b.ServiceID,
			CustomerName: b.CustomerName,
		})
		if err != nil {
			log.Printf("insert booking: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}
		//publish only  after rows is saved
		err = ch.PublishWithContext(context.Background(), "", "booking.created", false, false, amqp.Publishing{
			ContentType:  "aplication/json",
			DeliveryMode: amqp.Persistent,
			Body:         paylaod,
		})

		return c.Status(fiber.StatusCreated).JSON(b)
	})
	type checkServiceFromBookingRequest struct {
		ServiceID int64 `json:"service_id"`
	}
	app.Post("/checkservicefrombooking", func(c fiber.Ctx) error {

		ctx, cancel := context.WithTimeout(
			c.Context(),
			2*time.Second,
		)
		defer cancel()

		resp, err := catalogClient.ListServices(
			ctx,
			&catalogpb.ListServicesRequest{},
		)

		if err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "catalog service unavailable",
			})
		}

		return c.Status(fiber.StatusOK).JSON(resp)
	})
	app.Get("/servicesavaliable", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		resp, err := catalogClient.GetAvaliableServices(ctx, &catalogpb.ListAvaliableServicesRequest{})
		if err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": err.Error(),
			})
		}

		result := make([]fiber.Map, 0, len(resp.GetServices()))
		for _, srv := range resp.GetServices() {
			result = append(result, fiber.Map{
				"id":     srv.GetServiceId(),
				"name":   srv.GetServiceName(),
				"status": srv.GetServiceStatus(),
			})
		}

		return c.Status(fiber.StatusOK).JSON(result)
	})
	log.Fatal(app.Listen(":8081"))
}

type booking struct {
	ID           int64     `json:"id"`
	ServiceID    int64     `json:"service_id"`
	CustomerName string    `json:"customer_name"`
	Status       string    `json:"status"`
	CreateAt     time.Time `json:"create_at"`
}

type bookingRequest struct {
	ServiceID    int64  `json:"service_id"`
	CustomerName string `json:"customer_name"`
}

type bookingCreated struct {
	BookingID    int64  `json:"booking_id"`
	ServiceID    int64  `json:"service_id"`
	CustomerName string `json:"customer_name"`
}
