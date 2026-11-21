package main

import (
	"context"
	"gomicroservice/cmd/initializer"
	"log"
	"net"
	"strings"

	catalogpb "gomicroservice/proto"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

type catalogServer struct {
	catalogpb.UnimplementedCatalogServiceServer
	pool *pgxpool.Pool
}

func (s *catalogServer) CheckServiceExists(ctx context.Context, req *catalogpb.CheckServiceRequest) (*catalogpb.CheckServiceResponse, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM services WHERE  id = $1)",
		req.GetServiceId(),
	).Scan(&exists)
	if err != nil {
		return nil, err
	}
	return &catalogpb.CheckServiceResponse{Exists: exists}, nil
}
func (s *catalogServer) ListServices(
	ctx context.Context,
	req *catalogpb.ListServicesRequest,
) (*catalogpb.ListServicesResponse, error) {

	rows, err := s.pool.Query(
		ctx,
		"SELECT id, name, status FROM services ORDER BY id",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	services := make([]*catalogpb.Service, 0)

	for rows.Next() {
		var service catalogpb.Service

		err := rows.Scan(
			&service.ServiceId,
			&service.ServiceName,
			&service.ServiceStatus,
		)
		if err != nil {
			return nil, err
		}

		services = append(services, &service)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &catalogpb.ListServicesResponse{
		Services: services,
	}, nil
}

func (s *catalogServer) GetServiceByID(
	ctx context.Context,
	req *catalogpb.GetServiceRequest,
) (*catalogpb.GetServiceResponse, error) {

	var id int64
	var name string

	err := s.pool.QueryRow(
		ctx,
		"SELECT id, name FROM services WHERE id = $1",
		req.GetServiceId(),
	).Scan(&id, &name)

	if err != nil {
		return nil, err
	}

	return &catalogpb.GetServiceResponse{
		Id:   id,
		Name: name,
	}, nil
}
func (s *catalogServer) GetAvaliableServices(ctx context.Context, req *catalogpb.ListAvaliableServicesRequest) (*catalogpb.ListAvaliableServicesResponse, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, status FROM services WHERE status = 'available'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var services []*catalogpb.Service
	for rows.Next() {
		var item catalogpb.Service
		if err := rows.Scan(&item.ServiceId, &item.ServiceName, &item.ServiceStatus); err != nil {
			return nil, err
		}
		services = append(services, &item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &catalogpb.ListAvaliableServicesResponse{
		Services: services,
	}, nil
}

type serviceResponse struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type serviceRequest struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func main() {
	initializer.LoadEnv()
	pool := initializer.ConnectDB()
	defer pool.Close()
	lis, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(grpcServer, &catalogServer{pool: pool})
	go func() {
		log.Fatal(grpcServer.Serve(lis))
	}()
	app := fiber.New()
	app.Use(cors.New())

	app.Get("/services", func(c fiber.Ctx) error {
		rows, err := pool.Query(c.Context(), "SELECT id, name FROM services ORDER BY id")
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}
		defer rows.Close()

		list := []serviceResponse{}
		for rows.Next() {
			var s serviceResponse
			if err := rows.Scan(&s.ID, &s.Name); err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"error": "database error",
				})
			}
			list = append(list, s)
		}

		if err := rows.Err(); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		return c.JSON(list)
	})
	app.Post("/services", func(c fiber.Ctx) error {
		var body serviceRequest
		if err := c.Bind().Body(&body); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "invalid request body",
			})
		}

		name := strings.TrimSpace(body.Name)
		if name == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "name is required",
			})
		}

		status := strings.TrimSpace(body.Status)
		if status == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "staus is required avaliable,unavailable",
			})
		}

		var s serviceResponse
		err := pool.QueryRow(
			c.Context(),
			"INSERT INTO services (name,status) VALUES ($1,$2) RETURNING id, name,status",
			name, status,
		).Scan(&s.ID, &s.Name, &s.Status)

		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		return c.Status(fiber.StatusCreated).JSON(s)
	})
	log.Fatal(app.Listen(":8080"))
}
