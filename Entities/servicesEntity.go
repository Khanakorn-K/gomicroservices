package entities

import "go.mongodb.org/mongo-driver/v2/bson"

type Service struct {
	ID     bson.ObjectID `bson:"_id,omitempty" json:"id"`
	Name   string        `bson:"name" json:"name"`
	Status string        `bson:"status" json:"status"`
}
