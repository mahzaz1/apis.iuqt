package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"apis.iuqt/internal/modules/auth/model"
	authrepo "apis.iuqt/internal/modules/auth/repository"
	mediamodel "apis.iuqt/internal/modules/media/model"
	mediaservice "apis.iuqt/internal/modules/media/service"

	"go.mongodb.org/mongo-driver/v2/bson"
)

var (
	// ErrInvalidInput is returned for malformed profile fields.
	ErrInvalidInput = errors.New("invalid input")
	// ErrUserNotFound is returned when the authenticated user document is missing.
	ErrUserNotFound = errors.New("user not found")
	// ErrUsernameTaken is returned when the username belongs to another account.
	ErrUsernameTaken = errors.New("username already taken")
	// ErrProfileIncomplete is returned when first-time profile creation is missing required fields.
	ErrProfileIncomplete = errors.New("profile incomplete")
)

const (
	minUsernameLen    = 3
	maxUsernameLen    = 30
	maxDisplayNameLen = 50
	maxAddressLen     = 200
)

// MediaUploader uploads avatar files using the shared local media stack.
type MediaUploader interface {
	Upload(ctx context.Context, in mediaservice.UploadInput) (*mediaservice.UploadResult, error)
}

var (
	usernamePattern    = regexp.MustCompile(`^[a-z0-9_]+$`)
	phonePattern       = regexp.MustCompile(`^[0-9]{7,15}$`)
	countryCodePattern = regexp.MustCompile(`^\+[0-9]{1,4}$`)
	supportedGenders   = map[string]struct{}{
		"male":              {},
		"female":            {},
		"non_binary":        {},
		"prefer_not_to_say": {},
		"other":             {},
	}
)

// Service holds user profile business logic.
type Service struct {
	repo  *authrepo.Repository
	media MediaUploader
}

// New creates a users/profile service backed by the shared users collection.
// media may be nil; multipart avatar upload on UpdateMyProfile then returns invalid input.
func New(repo *authrepo.Repository, media MediaUploader) *Service {
	return &Service{repo: repo, media: media}
}

// ProfileResponse is the authenticated user's private profile.
// Email, phone, and address are included only because this is the owner's private view.
// Public profile endpoints must not expose email, phone, or address by default.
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
	ProfileImage        *string   `json:"profile_image"`
	ProfileImageMediaID *string   `json:"profile_image_media_id,omitempty"`
	Gender              *string   `json:"gender"`
	Address             *string   `json:"address"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// UpdateProfileInput is a partial profile update. Nil pointer means "not supplied".
type UpdateProfileInput struct {
	UserID       bson.ObjectID
	Username     *string
	DisplayName  *string
	ProfileImage *string // empty string clears avatar; non-empty URL is rejected
	Gender       *string
	Address      *string
	// AvatarFile is an optional local image upload (multipart field "file").
	AvatarFile     io.Reader
	AvatarFilename string
}

// UsernameAvailabilityResponse reports whether a username can be claimed.
// Available is true when the name is free, or when it already belongs to the caller.
type UsernameAvailabilityResponse struct {
	Username  string `json:"username"`
	Available bool   `json:"available"`
	IsOwn     bool   `json:"is_own"`
	Message   string `json:"message"`
}

// SearchUsersInput selects exactly one search method: username, or country_code + phone_number.
type SearchUsersInput struct {
	CallerID    bson.ObjectID
	Username    string
	CountryCode string
	PhoneNumber string
}

// PublicUserResponse is a privacy-safe user summary for search results.
// It must never include phone, email, address, or other private fields.
type PublicUserResponse struct {
	ID           string  `json:"id"`
	Username     *string `json:"username"`
	DisplayName  *string `json:"display_name"`
	ProfileImage *string `json:"profile_image"`
}

// GetMyProfile returns the authenticated user's private profile.
func (s *Service) GetMyProfile(ctx context.Context, userID bson.ObjectID) (*ProfileResponse, error) {
	user, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	return toProfileResponse(user), nil
}

// UpdateMyProfile creates or partially updates the authenticated user's profile.
func (s *Service) UpdateMyProfile(ctx context.Context, in UpdateProfileInput) (*ProfileResponse, error) {
	user, err := s.repo.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	creating := user.Username == "" && user.DisplayName == ""
	if creating {
		if in.Username == nil || strings.TrimSpace(*in.Username) == "" {
			return nil, fmt.Errorf("%w: username is required when creating a profile", ErrProfileIncomplete)
		}
		if in.DisplayName == nil || strings.TrimSpace(*in.DisplayName) == "" {
			return nil, fmt.Errorf("%w: display_name is required when creating a profile", ErrProfileIncomplete)
		}
	}

	setFields := bson.M{}
	unsetFields := bson.M{}

	if in.Username != nil {
		username, err := normalizeUsername(*in.Username)
		if err != nil {
			return nil, err
		}
		if username == "" {
			return nil, fmt.Errorf("%w: username cannot be empty", ErrInvalidInput)
		}
		if username != user.Username {
			existing, err := s.repo.FindByUsername(ctx, username)
			if err != nil {
				return nil, err
			}
			if existing != nil && existing.ID != in.UserID {
				return nil, ErrUsernameTaken
			}
			setFields["username"] = username
		}
	}

	if in.DisplayName != nil {
		displayName := strings.TrimSpace(*in.DisplayName)
		if displayName == "" {
			return nil, fmt.Errorf("%w: display_name cannot be empty", ErrInvalidInput)
		}
		if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
			return nil, fmt.Errorf("%w: display_name must be at most %d characters", ErrInvalidInput, maxDisplayNameLen)
		}
		setFields["display_name"] = displayName
	}

	if in.AvatarFile != nil {
		if s.media == nil {
			return nil, fmt.Errorf("%w: media upload is unavailable", ErrInvalidInput)
		}
		uploaded, err := s.media.Upload(ctx, mediaservice.UploadInput{
			OwnerID:          in.UserID,
			OriginalFilename: in.AvatarFilename,
			Reader:           in.AvatarFile,
			Purpose:          mediamodel.PurposeProfile,
		})
		if err != nil {
			return nil, err
		}
		if uploaded.Category != mediamodel.CategoryImage {
			return nil, fmt.Errorf("%w: profile avatar must be an image", ErrInvalidInput)
		}
		mediaOID, err := bson.ObjectIDFromHex(uploaded.MediaID)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid media id", ErrInvalidInput)
		}
		setFields["profile_image"] = uploaded.URL
		setFields["profile_image_media_id"] = mediaOID
	} else if in.ProfileImage != nil {
		imageURL := strings.TrimSpace(*in.ProfileImage)
		if imageURL == "" {
			unsetFields["profile_image"] = ""
			unsetFields["profile_image_media_id"] = ""
		} else {
			return nil, fmt.Errorf("%w: profile_image URL is not accepted; send multipart field \"file\" on PATCH /api/v1/profile/me", ErrInvalidInput)
		}
	}

	if in.Gender != nil {
		gender := strings.TrimSpace(strings.ToLower(*in.Gender))
		if gender == "" {
			unsetFields["gender"] = ""
		} else {
			if _, ok := supportedGenders[gender]; !ok {
				return nil, fmt.Errorf("%w: gender must be one of male, female, non_binary, prefer_not_to_say, other", ErrInvalidInput)
			}
			setFields["gender"] = gender
		}
	}

	if in.Address != nil {
		address := strings.TrimSpace(*in.Address)
		if address == "" {
			unsetFields["address"] = ""
		} else {
			if utf8.RuneCountInString(address) > maxAddressLen {
				return nil, fmt.Errorf("%w: address must be at most %d characters", ErrInvalidInput, maxAddressLen)
			}
			setFields["address"] = address
		}
	}

	if len(setFields) == 0 && len(unsetFields) == 0 {
		return toProfileResponse(user), nil
	}

	if err := s.repo.UpdateProfileFields(ctx, in.UserID, setFields, unsetFields); err != nil {
		if errors.Is(err, authrepo.ErrDuplicateUsername) {
			return nil, ErrUsernameTaken
		}
		if errors.Is(err, authrepo.ErrUserNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, err
	}

	updated, err := s.repo.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrUserNotFound
	}
	return toProfileResponse(updated), nil
}

// SearchUsers finds another user by username or by exact phone number + country code.
// The authenticated caller's own account is never returned.
func (s *Service) SearchUsers(ctx context.Context, in SearchUsersInput) (*PublicUserResponse, error) {
	usernameProvided := strings.TrimSpace(in.Username) != ""
	countryProvided := strings.TrimSpace(in.CountryCode) != ""
	phoneProvided := strings.TrimSpace(in.PhoneNumber) != ""
	phoneMethod := countryProvided || phoneProvided

	switch {
	case usernameProvided && phoneMethod:
		return nil, fmt.Errorf("%w: provide either username or country_code and phone_number, not both", ErrInvalidInput)
	case !usernameProvided && !phoneMethod:
		return nil, fmt.Errorf("%w: provide username, or both country_code and phone_number", ErrInvalidInput)
	case phoneMethod && (!countryProvided || !phoneProvided):
		return nil, fmt.Errorf("%w: country_code and phone_number are both required for phone search", ErrInvalidInput)
	}

	var (
		user *model.User
		err  error
	)

	if usernameProvided {
		username, normErr := normalizeUsername(in.Username)
		if normErr != nil {
			return nil, normErr
		}
		if username == "" {
			return nil, fmt.Errorf("%w: username is required", ErrInvalidInput)
		}
		user, err = s.repo.FindByUsername(ctx, username)
	} else {
		phone, countryCode, normErr := normalizePhoneInput(in.PhoneNumber, in.CountryCode)
		if normErr != nil {
			return nil, normErr
		}
		user, err = s.repo.FindByPhone(ctx, countryCode, phone)
	}
	if err != nil {
		return nil, err
	}
	if user == nil || user.ID == in.CallerID {
		return nil, ErrUserNotFound
	}
	return toPublicUserResponse(user), nil
}

// CheckUsernameAvailability reports whether the username is free for the authenticated user.
func (s *Service) CheckUsernameAvailability(ctx context.Context, userID bson.ObjectID, rawUsername string) (*UsernameAvailabilityResponse, error) {
	username, err := normalizeUsername(rawUsername)
	if err != nil {
		return nil, err
	}
	if username == "" {
		return nil, fmt.Errorf("%w: username is required", ErrInvalidInput)
	}

	existing, err := s.repo.FindByUsername(ctx, username)
	if err != nil {
		return nil, err
	}

	resp := &UsernameAvailabilityResponse{Username: username}
	switch {
	case existing == nil:
		resp.Available = true
		resp.Message = "username is available"
	case existing.ID == userID:
		resp.Available = true
		resp.IsOwn = true
		resp.Message = "this is your current username"
	default:
		resp.Available = false
		resp.Message = "username is already taken"
	}
	return resp, nil
}

func normalizeUsername(raw string) (string, error) {
	username := strings.ToLower(strings.TrimSpace(raw))
	if username == "" {
		return "", nil
	}
	length := utf8.RuneCountInString(username)
	if length < minUsernameLen || length > maxUsernameLen {
		return "", fmt.Errorf("%w: username must be %d-%d characters", ErrInvalidInput, minUsernameLen, maxUsernameLen)
	}
	if !usernamePattern.MatchString(username) {
		return "", fmt.Errorf("%w: username may only contain lowercase letters, digits, and underscores", ErrInvalidInput)
	}
	return username, nil
}

func normalizePhoneInput(phone, countryCode string) (string, string, error) {
	phone = strings.TrimSpace(phone)
	countryCode = strings.TrimSpace(countryCode)

	if phone == "" || countryCode == "" {
		return "", "", fmt.Errorf("%w: phone_number and country_code are required", ErrInvalidInput)
	}

	phone = strings.TrimPrefix(phone, "0")
	if strings.HasPrefix(phone, "+") {
		return "", "", fmt.Errorf("%w: phone_number must be the national number without country code", ErrInvalidInput)
	}
	if !phonePattern.MatchString(phone) {
		return "", "", fmt.Errorf("%w: phone_number must be 7-15 digits", ErrInvalidInput)
	}
	if !countryCodePattern.MatchString(countryCode) {
		return "", "", fmt.Errorf("%w: country_code must look like +92", ErrInvalidInput)
	}
	return phone, countryCode, nil
}

func toPublicUserResponse(user *model.User) *PublicUserResponse {
	resp := &PublicUserResponse{ID: user.ID.Hex()}
	if user.Username != "" {
		username := user.Username
		resp.Username = &username
	}
	if user.DisplayName != "" {
		displayName := user.DisplayName
		resp.DisplayName = &displayName
	}
	if user.ProfileImage != "" {
		profileImage := user.ProfileImage
		resp.ProfileImage = &profileImage
	}
	return resp
}

func toProfileResponse(user *model.User) *ProfileResponse {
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
	if user.ProfileImageMediaID != nil && !user.ProfileImageMediaID.IsZero() {
		mediaID := user.ProfileImageMediaID.Hex()
		profile.ProfileImageMediaID = &mediaID
	}
	if user.Gender != "" {
		gender := user.Gender
		profile.Gender = &gender
	}
	if user.Address != "" {
		address := user.Address
		profile.Address = &address
	}
	return profile
}
