package service

import (
	"errors"
	"testing"

	"apis.iuqt/internal/modules/auth/model"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestNormalizeUsername(t *testing.T) {
	t.Parallel()

	got, err := normalizeUsername("  Ahzaz_01 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "ahzaz_01" {
		t.Fatalf("got %q, want %q", got, "ahzaz_01")
	}

	if _, err := normalizeUsername("ab"); err == nil {
		t.Fatal("expected error for short username")
	}
	if _, err := normalizeUsername("Bad-Name"); err == nil {
		t.Fatal("expected error for invalid characters")
	}
}

func TestValidateCloudinaryURL(t *testing.T) {
	t.Parallel()

	if err := validateCloudinaryURL("https://res.cloudinary.com/demo/image/upload/sample.jpg"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := validateCloudinaryURL("https://example.com/photo.jpg"); err == nil {
		t.Fatal("expected error for non-cloudinary host")
	}
	if err := validateCloudinaryURL("http://res.cloudinary.com/demo/image/upload/sample.jpg"); err == nil {
		t.Fatal("expected error for non-https URL")
	}
}

func TestNormalizePhoneInput(t *testing.T) {
	t.Parallel()

	phone, code, err := normalizePhoneInput(" 03001234567 ", " +92 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if phone != "3001234567" || code != "+92" {
		t.Fatalf("got phone=%q code=%q", phone, code)
	}

	if _, _, err := normalizePhoneInput("+923001234567", "+92"); err == nil {
		t.Fatal("expected error when phone includes country code")
	}
	if _, _, err := normalizePhoneInput("3001234567", "92"); err == nil {
		t.Fatal("expected error for country code without +")
	}
}

func TestSearchUsersInputValidation(t *testing.T) {
	t.Parallel()

	svc := &Service{}
	callerID := bson.NewObjectID()

	_, err := svc.SearchUsers(t.Context(), SearchUsersInput{CallerID: callerID})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing params, got %v", err)
	}

	_, err = svc.SearchUsers(t.Context(), SearchUsersInput{
		CallerID:    callerID,
		Username:    "ahzaz",
		CountryCode: "+92",
		PhoneNumber: "3001234567",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for conflicting params, got %v", err)
	}

	_, err = svc.SearchUsers(t.Context(), SearchUsersInput{
		CallerID:    callerID,
		CountryCode: "+92",
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for incomplete phone search, got %v", err)
	}
}

func TestToPublicUserResponseOmitsPrivateFields(t *testing.T) {
	t.Parallel()

	user := &model.User{
		ID:           bson.NewObjectID(),
		PhoneNumber:  "3001234567",
		CountryCode:  "+92",
		Email:        "secret@example.com",
		Username:     "ahzaz",
		DisplayName:  "Ahzaz",
		ProfileImage: "https://res.cloudinary.com/demo/image/upload/sample.jpg",
		Address:      "Karachi",
		Gender:       "male",
	}

	got := toPublicUserResponse(user)
	if got.ID != user.ID.Hex() {
		t.Fatalf("got id %q, want %q", got.ID, user.ID.Hex())
	}
	if got.Username == nil || *got.Username != "ahzaz" {
		t.Fatalf("unexpected username: %#v", got.Username)
	}
	if got.DisplayName == nil || *got.DisplayName != "Ahzaz" {
		t.Fatalf("unexpected display name: %#v", got.DisplayName)
	}
	if got.ProfileImage == nil || *got.ProfileImage != user.ProfileImage {
		t.Fatalf("unexpected profile image: %#v", got.ProfileImage)
	}
}
