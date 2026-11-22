package entities

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type BookingEntity struct {
	ID           bson.ObjectID `bson:"_id,omitempty" json:"id"`
	ServiceID    bson.ObjectID `bson:"service_id" json:"service_id"`
	CustomerName string        `bson:"customer_name" json:"customer_name"`
	Status       string        `bson:"status" json:"status"`
	CreateAt     time.Time     `bson:"create_at" json:"create_at"`
}
