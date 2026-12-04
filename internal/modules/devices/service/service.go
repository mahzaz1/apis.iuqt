package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"apis.iuqt/internal/modules/devices/model"
	devicesrepo "apis.iuqt/internal/modules/devices/repository"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	ErrInvalidInput = errors.New("invalid input")
	ErrNotFound     = errors.New("device not found")
)

// Service manages device push tokens.
type Service struct {
	repo *devicesrepo.Repository
}

// New creates a devices service.
func New(repo *devicesrepo.Repository) *Service {
	return &Service{repo: repo}
}

// DeviceResponse is the API representation.
type DeviceResponse struct {
	ID        string    `json:"id"`
	DeviceID  string    `json:"device_id"`
	Platform  string    `json:"platform"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RegisterInput registers or updates a device token.
type RegisterInput struct {
	UserID   bson.ObjectID
	DeviceID string
	Token    string
	Platform string
}

// Register upserts a device token.
func (s *Service) Register(ctx context.Context, in RegisterInput) (*DeviceResponse, error) {
	deviceID := strings.TrimSpace(in.DeviceID)
	token := strings.TrimSpace(in.Token)
	platform := strings.ToLower(strings.TrimSpace(in.Platform))
	if deviceID == "" {
		return nil, fmt.Errorf("%w: device_id is required", ErrInvalidInput)
	}
	if token == "" {
		return nil, fmt.Errorf("%w: token is required", ErrInvalidInput)
	}
	if platform != "ios" && platform != "android" {
		return nil, fmt.Errorf("%w: platform must be ios or android", ErrInvalidInput)
	}
	doc, err := s.repo.Upsert(ctx, in.UserID, deviceID, token, platform)
	if err != nil {
		return nil, err
	}
	return toResponse(doc), nil
}

// List returns the user's devices.
func (s *Service) List(ctx context.Context, userID bson.ObjectID) ([]DeviceResponse, error) {
	items, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]DeviceResponse, 0, len(items))
	for i := range items {
		out = append(out, *toResponse(&items[i]))
	}
	return out, nil
}

// Unregister deletes a device.
func (s *Service) Unregister(ctx context.Context, userID bson.ObjectID, deviceID string) error {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return fmt.Errorf("%w: device_id is required", ErrInvalidInput)
	}
	if err := s.repo.Delete(ctx, userID, deviceID); err != nil {
		if errors.Is(err, devicesrepo.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func toResponse(d *model.DeviceToken) *DeviceResponse {
	return &DeviceResponse{
		ID: d.ID.Hex(), DeviceID: d.DeviceID, Platform: d.Platform, Token: d.Token,
		CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
	}
}
