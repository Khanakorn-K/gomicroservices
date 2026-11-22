package main

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	entities "gomicroservice/Entities"
	"gomicroservice/cmd/initializer"
	catalogpb "gomicroservice/proto"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type bookingRequest struct {
	ServiceID    string `json:"service_id"`
	CustomerName string `json:"customer_name"`
}

type bookingCreated struct {
	BookingID    string `json:"booking_id"`
	ServiceID    string `json:"service_id"`
	CustomerName string `json:"customer_name"`
}

func main() {
	initializer.LoadEnv()
	client, db := initializer.ConnectDB()
	defer client.Disconnect(context.Background())

	bookingCol := db.Collection("bookings")

	conn, err := grpc.NewClient(
		"localhost:50051",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	catalogClient := catalogpb.NewCatalogServiceClient(conn)

	amqpConn, err := amqp.Dial("amqp://homefix:homefix@localhost:5672/")
	if err != nil {
		log.Fatal("RabbitMQ connection error: ", err)
	}
	defer amqpConn.Close()

	ch, err := amqpConn.Channel()
	if err != nil {
		log.Fatal("RabbitMQ channel error: ", err)
	}
	defer ch.Close()

	var publishMu sync.Mutex

	_, err = ch.QueueDeclare("booking.created", true, false, false, false, nil)
	if err != nil {
		log.Fatal("QueueDeclare error: ", err)
	}

	app := fiber.New()
	app.Use(cors.New())

	app.Get("/bookings", func(c fiber.Ctx) error {
		cursor, err := bookingCol.Find(c.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		if err != nil {
			log.Printf("query bookings: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}
		defer cursor.Close(c.Context())

		list := make([]entities.BookingEntity, 0)
		if err := cursor.All(c.Context(), &list); err != nil {
			log.Printf("decode bookings: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		return c.Status(fiber.StatusOK).JSON(list)
	})

	app.Post("/booking", func(c fiber.Ctx) error {
		var body bookingRequest
		if err := c.Bind().Body(&body); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid request body",
			})
		}

		serviceOID, err := bson.ObjectIDFromHex(strings.TrimSpace(body.ServiceID))
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid service_id",
			})
		}

		customerName := strings.TrimSpace(body.CustomerName)
		if customerName == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "customer_name is required",
			})
		}

		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		resp, err := catalogClient.CheckServiceExists(
			ctx,
			&catalogpb.CheckServiceRequest{
				ServiceId: serviceOID.Hex(),
			},
		)
		if err != nil {
			log.Printf("CheckServiceExists: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "catalog service unavailable",
			})
		}

		if !resp.GetExists() {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error": "service not found",
			})
		}

		b := entities.BookingEntity{
			ID:           bson.NewObjectID(),
			ServiceID:    serviceOID,
			CustomerName: customerName,
			Status:       "pending",
			CreateAt:     time.Now(),
		}

		if _, err := bookingCol.InsertOne(ctx, b); err != nil {
			log.Printf("insert booking: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		payload, err := json.Marshal(bookingCreated{
			BookingID:    b.ID.Hex(),
			ServiceID:    b.ServiceID.Hex(),
			CustomerName: b.CustomerName,
		})
		if err != nil {
			log.Printf("marshal booking event: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":      "failed to create booking event",
				"booking_id": b.ID.Hex(),
			})
		}

		publishCtx, publishCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer publishCancel()

		publishMu.Lock()
		err = ch.PublishWithContext(
			publishCtx,
			"",
			"booking.created",
			false,
			false,
			amqp.Publishing{
				ContentType:  "application/json",
				DeliveryMode: amqp.Persistent,
				Body:         payload,
			},
		)
		publishMu.Unlock()

		if err != nil {
			log.Printf("publish booking.created: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":      "booking saved but event publishing failed",
				"booking_id": b.ID.Hex(),
			})
		}

		return c.Status(fiber.StatusCreated).JSON(b)
	})

	app.Post("/services/checkservicefrombooking", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		resp, err := catalogClient.ListServices(ctx, &catalogpb.ListServicesRequest{})
		if err != nil {
			log.Printf("ListServices: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "catalog service unavailable",
			})
		}

		return c.Status(fiber.StatusOK).JSON(resp)
	})

	app.Get("/services/available", func(c fiber.Ctx) error {
		ctx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
		defer cancel()

		resp, err := catalogClient.GetAvailableServices(ctx, &catalogpb.ListAvailableServicesRequest{})
		if err != nil {
			log.Printf("GetAvailableServices: %v", err)
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"error": "catalog service unavailable",
			})
		}

		result := make([]fiber.Map, 0)
		for _, srv := range resp.GetServices() {
			result = append(result, fiber.Map{
				"id":     srv.GetServiceId(),
				"name":   srv.GetServiceName(),
				"status": srv.GetServiceStatus(),
			})
		}

		return c.Status(fiber.StatusOK).JSON(result)
	})

	log.Println("Booking Service running on port 8081")
	log.Fatal(app.Listen(":8081"))
}
