package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ProfileResponse is the authenticated user's private profile.
// It never includes passwords, OTPs, JWTs, or session secrets.
// Email, phone, and address are included because this is the owner's private view.
type ProfileResponse struct {
	ID            string    `json:"id"`
	PhoneNumber   string    `json:"phone_number"`
	CountryCode   string    `json:"country_code"`
	HomeCountry   string    `json:"home_country"`
	HomeRegion    string    `json:"home_region"`
	Email         *string   `json:"email"`
	EmailVerified bool      `json:"email_verified"`
	Username      *string   `json:"username"`
	DisplayName   *string   `json:"display_name"`
	ProfileImage  *string   `json:"profile_image"`
	Gender        *string   `json:"gender"`
	Address       *string   `json:"address"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// GetProfile returns the authenticated user's profile from MongoDB.
func (s *Service) GetProfile(ctx context.Context, userID bson.ObjectID) (*ProfileResponse, error) {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	profile := &ProfileResponse{
		ID:            user.ID.Hex(),
		PhoneNumber:   user.PhoneNumber,
		CountryCode:   user.CountryCode,
		HomeCountry:   user.HomeCountry,
		HomeRegion:    user.HomeRegion,
		EmailVerified: user.EmailVerified,
		CreatedAt:     user.CreatedAt,
		UpdatedAt:     user.UpdatedAt,
	}
	if user.Email != "" {
		email := user.Email
		profile.Email = &email
	}
	if user.Username != "" {
		username := user.Username
		profile.Username = &username
	}
	if user.DisplayName != "" {
		displayName := user.DisplayName
		profile.DisplayName = &displayName
	}
	if user.ProfileImage != "" {
		profileImage := user.ProfileImage
		profile.ProfileImage = &profileImage
	}
	if user.Gender != "" {
		gender := user.Gender
		profile.Gender = &gender
	}
	if user.Address != "" {
		address := user.Address
		profile.Address = &address
	}

	return profile, nil
}
