package database

import (
	"context"
	"fmt"
	"time"

	"apis.iuqt/internal/config"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// Mongo wraps the MongoDB client and selected database.
type Mongo struct {
	Client   *mongo.Client
	Database *mongo.Database
}

// Connect establishes a MongoDB connection, verifies it with Ping, and returns a handle.
func Connect(ctx context.Context, cfg *config.Config) (*Mongo, error) {
	clientOpts := options.Client().ApplyURI(cfg.MongoURI)

	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("mongo connect: %w (check MONGO_URI; mongodb+srv needs working DNS)", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := client.Ping(pingCtx, readpref.Primary()); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, fmt.Errorf("mongo ping: %w", err)
	}

	return &Mongo{
		Client:   client,
		Database: client.Database(cfg.MongoDB),
	}, nil
}

// Disconnect closes the MongoDB client connection.
func (m *Mongo) Disconnect(ctx context.Context) error {
	if m == nil || m.Client == nil {
		return nil
	}
	if err := m.Client.Disconnect(ctx); err != nil {
		return fmt.Errorf("mongo disconnect: %w", err)
	}
	return nil
}
