package main

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"

	entities "gomicroservice/Entities"
	"gomicroservice/cmd/initializer"
	catalogpb "gomicroservice/proto"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type catalogServer struct {
	catalogpb.UnimplementedCatalogServiceServer
	col *mongo.Collection
}

func toProto(m entities.Service) *catalogpb.Service {
	return &catalogpb.Service{
		ServiceId:     m.ID.Hex(),
		ServiceName:   m.Name,
		ServiceStatus: m.Status,
	}
}

func (s *catalogServer) CheckServiceExists(ctx context.Context, req *catalogpb.CheckServiceRequest) (*catalogpb.CheckServiceResponse, error) {
	oid, err := bson.ObjectIDFromHex(req.GetServiceId())
	if err != nil {
		return &catalogpb.CheckServiceResponse{Exists: false}, nil
	}

	count, err := s.col.CountDocuments(ctx, bson.M{"_id": oid})
	if err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}

	return &catalogpb.CheckServiceResponse{Exists: count > 0}, nil
}

func (s *catalogServer) ListServices(ctx context.Context, _ *catalogpb.ListServicesRequest) (*catalogpb.ListServicesResponse, error) {
	cursor, err := s.col.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}
	defer cursor.Close(ctx)

	var rows []entities.Service
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}

	services := make([]*catalogpb.Service, 0, len(rows))
	for _, r := range rows {
		services = append(services, toProto(r))
	}

	return &catalogpb.ListServicesResponse{Services: services}, nil
}

func (s *catalogServer) GetServiceByID(ctx context.Context, req *catalogpb.GetServiceRequest) (*catalogpb.GetServiceResponse, error) {
	oid, err := bson.ObjectIDFromHex(req.GetServiceId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid service_id")
	}

	var svc entities.Service
	err = s.col.FindOne(ctx, bson.M{"_id": oid}).Decode(&svc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, status.Error(codes.NotFound, "service not found")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}

	return &catalogpb.GetServiceResponse{
		Id:   svc.ID.Hex(),
		Name: svc.Name,
	}, nil
}

func (s *catalogServer) GetAvailableServices(ctx context.Context, _ *catalogpb.ListAvailableServicesRequest) (*catalogpb.ListAvailableServicesResponse, error) {
	cursor, err := s.col.Find(ctx, bson.M{"status": "available"}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}
	defer cursor.Close(ctx)

	var rows []entities.Service
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, status.Error(codes.Internal, "database error")
	}

	services := make([]*catalogpb.Service, 0, len(rows))
	for _, r := range rows {
		services = append(services, toProto(r))
	}

	return &catalogpb.ListAvailableServicesResponse{Services: services}, nil
}

type serviceRequest struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func main() {
	initializer.LoadEnv()
	client, db := initializer.ConnectDB()
	defer client.Disconnect(context.Background())

	serviceCol := db.Collection("services")

	lis, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	grpcServer := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(grpcServer, &catalogServer{col: serviceCol})
	go func() {
		log.Fatal(grpcServer.Serve(lis))
	}()

	app := fiber.New()
	app.Use(cors.New())

	app.Get("/services", func(c fiber.Ctx) error {
		cursor, err := serviceCol.Find(c.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}
		defer cursor.Close(c.Context())

		list := make([]entities.Service, 0)
		if err := cursor.All(c.Context(), &list); err != nil {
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

		statusValue := strings.TrimSpace(body.Status)
		if statusValue == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"error": "status is required: available, unavailable",
			})
		}

		svc := entities.Service{
			ID:     bson.NewObjectID(),
			Name:   name,
			Status: statusValue,
		}

		if _, err := serviceCol.InsertOne(c.Context(), svc); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error": "database error",
			})
		}

		return c.Status(fiber.StatusCreated).JSON(svc)
	})

	log.Fatal(app.Listen(":8080"))
}
