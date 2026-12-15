package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"apis.iuqt/internal/modules/auth/model"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	usersCollection      = "users"
	sessionsCollection   = "sessions"
	emailCodesCollection = "email_verification_codes"
)

// Repository provides MongoDB access for authentication data.
type Repository struct {
	users      *mongo.Collection
	sessions   *mongo.Collection
	emailCodes *mongo.Collection
}

// New creates an auth repository bound to the given database.
func New(db *mongo.Database) *Repository {
	return &Repository{
		users:      db.Collection(usersCollection),
		sessions:   db.Collection(sessionsCollection),
		emailCodes: db.Collection(emailCodesCollection),
	}
}

// EnsureIndexes creates indexes required for authentication data.
func (r *Repository) EnsureIndexes(ctx context.Context) error {
	_, err := r.users.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "country_code", Value: 1},
			{Key: "phone_number", Value: 1},
		},
		Options: options.Index().SetUnique(true).SetName("uniq_country_phone"),
	})
	if err != nil {
		return fmt.Errorf("ensure users phone unique index: %w", err)
	}

	_, err = r.users.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "email", Value: 1}},
		Options: options.Index().SetUnique(true).SetSparse(true).SetName("uniq_email_sparse"),
	})
	if err != nil {
		return fmt.Errorf("ensure users email unique index: %w", err)
	}

	_, err = r.users.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "username", Value: 1}},
		Options: options.Index().SetUnique(true).SetSparse(true).SetName("uniq_username_sparse"),
	})
	if err != nil {
		return fmt.Errorf("ensure users username unique index: %w", err)
	}

	_, err = r.sessions.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "refresh_token_hash", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_refresh_token_hash"),
	})
	if err != nil {
		return fmt.Errorf("ensure sessions refresh hash unique index: %w", err)
	}

	_, err = r.sessions.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}},
		Options: options.Index().SetName("idx_sessions_user_id"),
	})
	if err != nil {
		return fmt.Errorf("ensure sessions user_id index: %w", err)
	}

	_, err = r.emailCodes.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "user_id", Value: 1}},
		Options: options.Index().SetUnique(true).SetName("uniq_email_code_user"),
	})
	if err != nil {
		return fmt.Errorf("ensure email code user unique index: %w", err)
	}

	return nil
}

// FindByPhone returns the user for the given country code and phone number.
func (r *Repository) FindByPhone(ctx context.Context, countryCode, phoneNumber string) (*model.User, error) {
	var user model.User
	err := r.users.FindOne(ctx, bson.M{
		"country_code": countryCode,
		"phone_number": phoneNumber,
	}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find user by phone: %w", err)
	}
	return &user, nil
}

// FindByID returns a user by ObjectID.
func (r *Repository) FindByID(ctx context.Context, id bson.ObjectID) (*model.User, error) {
	var user model.User
	err := r.users.FindOne(ctx, bson.M{"_id": id}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find user by id: %w", err)
	}
	return &user, nil
}

// FindByIDs returns users matching the given ObjectIDs. Missing IDs are omitted.
func (r *Repository) FindByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cursor, err := r.users.Find(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return nil, fmt.Errorf("find users by ids: %w", err)
	}
	defer cursor.Close(ctx)

	var users []*model.User
	for cursor.Next(ctx) {
		var user model.User
		if err := cursor.Decode(&user); err != nil {
			return nil, fmt.Errorf("decode user: %w", err)
		}
		users = append(users, &user)
	}
	if err := cursor.Err(); err != nil {
		return nil, fmt.Errorf("iterate users by ids: %w", err)
	}
	return users, nil
}

// FindByEmail returns a user by email address.
func (r *Repository) FindByEmail(ctx context.Context, email string) (*model.User, error) {
	var user model.User
	err := r.users.FindOne(ctx, bson.M{"email": email}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find user by email: %w", err)
	}
	return &user, nil
}

// CreateUser inserts a new user document.
func (r *Repository) CreateUser(ctx context.Context, user *model.User) error {
	now := time.Now().UTC()
	user.CreatedAt = now
	user.UpdatedAt = now
	user.EmailVerified = false

	result, err := r.users.InsertOne(ctx, user)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return ErrDuplicatePhone
		}
		return fmt.Errorf("insert user: %w", err)
	}

	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		user.ID = oid
	}
	return nil
}

// SetUserEmail stores a pending (unverified) email on the user.
func (r *Repository) SetUserEmail(ctx context.Context, userID bson.ObjectID, email string) error {
	now := time.Now().UTC()
	_, err := r.users.UpdateOne(ctx, bson.M{"_id": userID}, bson.M{
		"$set": bson.M{
			"email":          email,
			"email_verified": false,
			"updated_at":     now,
		},
	})
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return ErrDuplicateEmail
		}
		return fmt.Errorf("set user email: %w", err)
	}
	return nil
}

// FindByUsername returns a user by normalized username.
func (r *Repository) FindByUsername(ctx context.Context, username string) (*model.User, error) {
	var user model.User
	err := r.users.FindOne(ctx, bson.M{"username": username}).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find user by username: %w", err)
	}
	return &user, nil
}

// SetLastSeenAt stores when the user last went offline (WhatsApp-style last seen).
func (r *Repository) SetLastSeenAt(ctx context.Context, userID bson.ObjectID, at time.Time) error {
	now := time.Now().UTC()
	seen := at.UTC()
	_, err := r.users.UpdateOne(ctx, bson.M{"_id": userID}, bson.M{
		"$set": bson.M{
			"last_seen_at": seen,
			"updated_at":   now,
		},
	})
	if err != nil {
		return fmt.Errorf("set last_seen_at: %w", err)
	}
	return nil
}

// UpdateProfileFields applies a partial profile update to the user document.
// setFields are written with $set; unsetFields are removed with $unset.
func (r *Repository) UpdateProfileFields(ctx context.Context, userID bson.ObjectID, setFields bson.M, unsetFields bson.M) error {
	now := time.Now().UTC()
	set := bson.M{"updated_at": now}
	for key, value := range setFields {
		set[key] = value
	}

	update := bson.M{"$set": set}
	if len(unsetFields) > 0 {
		update["$unset"] = unsetFields
	}

	result, err := r.users.UpdateOne(ctx, bson.M{"_id": userID}, update)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return ErrDuplicateUsername
		}
		return fmt.Errorf("update user profile: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrUserNotFound
	}
	return nil
}

// MarkEmailVerified marks the user's email as verified.
func (r *Repository) MarkEmailVerified(ctx context.Context, userID bson.ObjectID, email string) error {
	now := time.Now().UTC()
	result, err := r.users.UpdateOne(ctx, bson.M{"_id": userID, "email": email}, bson.M{
		"$set": bson.M{
			"email_verified": true,
			"updated_at":     now,
		},
	})
	if err != nil {
		return fmt.Errorf("mark email verified: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrUserNotFound
	}
	return nil
}

// CreateSession inserts a refresh-token session document.
func (r *Repository) CreateSession(ctx context.Context, session *model.Session) error {
	now := time.Now().UTC()
	session.CreatedAt = now

	result, err := r.sessions.InsertOne(ctx, session)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	if oid, ok := result.InsertedID.(bson.ObjectID); ok {
		session.ID = oid
	}
	return nil
}

// FindSessionByRefreshHash returns a session by hashed refresh token.
func (r *Repository) FindSessionByRefreshHash(ctx context.Context, refreshTokenHash string) (*model.Session, error) {
	var session model.Session
	err := r.sessions.FindOne(ctx, bson.M{"refresh_token_hash": refreshTokenHash}).Decode(&session)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find session by refresh hash: %w", err)
	}
	return &session, nil
}

// RotateSession replaces the refresh-token hash and expiry on an active session owned by the user.
func (r *Repository) RotateSession(ctx context.Context, sessionID, userID bson.ObjectID, newHash string, expiresAt time.Time) error {
	result, err := r.sessions.UpdateOne(ctx, bson.M{
		"_id":        sessionID,
		"user_id":    userID,
		"revoked_at": nil,
	}, bson.M{
		"$set": bson.M{
			"refresh_token_hash": newHash,
			"expires_at":         expiresAt,
		},
	})
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return ErrSessionConflict
		}
		return fmt.Errorf("rotate session: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrSessionNotFound
	}
	return nil
}

// RevokeAllActiveSessionsForUser marks every non-revoked session for the user as revoked.
// Used for single-session login: a new login invalidates all previous devices.
func (r *Repository) RevokeAllActiveSessionsForUser(ctx context.Context, userID bson.ObjectID) (int64, error) {
	now := time.Now().UTC()
	result, err := r.sessions.UpdateMany(ctx, bson.M{
		"user_id":    userID,
		"revoked_at": nil,
	}, bson.M{
		"$set": bson.M{"revoked_at": now},
	})
	if err != nil {
		return 0, fmt.Errorf("revoke all sessions: %w", err)
	}
	return result.ModifiedCount, nil
}

// CountActiveSessionsForUser returns how many non-revoked, non-expired sessions the user has.
func (r *Repository) CountActiveSessionsForUser(ctx context.Context, userID bson.ObjectID) (int64, error) {
	n, err := r.sessions.CountDocuments(ctx, bson.M{
		"user_id":    userID,
		"revoked_at": nil,
		"expires_at": bson.M{"$gt": time.Now().UTC()},
	})
	if err != nil {
		return 0, fmt.Errorf("count active sessions: %w", err)
	}
	return n, nil
}

// IsSessionActive reports whether the session exists, belongs to userID, is not revoked, and not expired.
func (r *Repository) IsSessionActive(ctx context.Context, sessionID, userID bson.ObjectID) (bool, error) {
	err := r.sessions.FindOne(ctx, bson.M{
		"_id":        sessionID,
		"user_id":    userID,
		"revoked_at": nil,
		"expires_at": bson.M{"$gt": time.Now().UTC()},
	}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check session active: %w", err)
	}
	return true, nil
}

// RevokeSession marks a session revoked for the owning user only.
func (r *Repository) RevokeSession(ctx context.Context, sessionID, userID bson.ObjectID) error {
	now := time.Now().UTC()
	result, err := r.sessions.UpdateOne(ctx, bson.M{
		"_id":        sessionID,
		"user_id":    userID,
		"revoked_at": nil,
	}, bson.M{
		"$set": bson.M{"revoked_at": now},
	})
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if result.MatchedCount == 0 {
		// Either missing, already revoked, or belongs to another user.
		existing, findErr := r.findSessionByID(ctx, sessionID)
		if findErr != nil {
			return findErr
		}
		if existing == nil {
			return ErrSessionNotFound
		}
		if existing.UserID != userID {
			return ErrSessionForbidden
		}
		if existing.RevokedAt != nil {
			return ErrSessionRevoked
		}
		return ErrSessionNotFound
	}
	return nil
}

// SetSessionExpiresAt is used by tests to force an expired session.
func (r *Repository) SetSessionExpiresAt(ctx context.Context, sessionID bson.ObjectID, expiresAt time.Time) error {
	result, err := r.sessions.UpdateOne(ctx, bson.M{"_id": sessionID}, bson.M{
		"$set": bson.M{"expires_at": expiresAt},
	})
	if err != nil {
		return fmt.Errorf("set session expiry: %w", err)
	}
	if result.MatchedCount == 0 {
		return ErrSessionNotFound
	}
	return nil
}

func (r *Repository) findSessionByID(ctx context.Context, sessionID bson.ObjectID) (*model.Session, error) {
	var session model.Session
	err := r.sessions.FindOne(ctx, bson.M{"_id": sessionID}).Decode(&session)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find session by id: %w", err)
	}
	return &session, nil
}

// UpsertEmailCode creates or replaces the active email verification code for a user.
func (r *Repository) UpsertEmailCode(ctx context.Context, code *model.EmailVerificationCode) error {
	now := time.Now().UTC()
	if code.CreatedAt.IsZero() {
		code.CreatedAt = now
	}
	code.UpdatedAt = now

	opts := options.UpdateOne().SetUpsert(true)
	_, err := r.emailCodes.UpdateOne(
		ctx,
		bson.M{"user_id": code.UserID},
		bson.M{
			"$set": bson.M{
				"email":        code.Email,
				"code_hash":    code.CodeHash,
				"attempts":     code.Attempts,
				"send_count":   code.SendCount,
				"expires_at":   code.ExpiresAt,
				"last_sent_at": code.LastSentAt,
				"updated_at":   code.UpdatedAt,
			},
			"$setOnInsert": bson.M{
				"user_id":    code.UserID,
				"created_at": code.CreatedAt,
			},
		},
		opts,
	)
	if err != nil {
		return fmt.Errorf("upsert email verification code: %w", err)
	}
	return nil
}

// FindEmailCodeByUserID returns the active email verification code for a user.
func (r *Repository) FindEmailCodeByUserID(ctx context.Context, userID bson.ObjectID) (*model.EmailVerificationCode, error) {
	var code model.EmailVerificationCode
	err := r.emailCodes.FindOne(ctx, bson.M{"user_id": userID}).Decode(&code)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find email verification code: %w", err)
	}
	return &code, nil
}

// IncrementEmailCodeAttempts increments failed verification attempts.
func (r *Repository) IncrementEmailCodeAttempts(ctx context.Context, userID bson.ObjectID) error {
	_, err := r.emailCodes.UpdateOne(ctx, bson.M{"user_id": userID}, bson.M{
		"$inc": bson.M{"attempts": 1},
		"$set": bson.M{"updated_at": time.Now().UTC()},
	})
	if err != nil {
		return fmt.Errorf("increment email code attempts: %w", err)
	}
	return nil
}

// DeleteEmailCode removes the active email verification code for a user.
func (r *Repository) DeleteEmailCode(ctx context.Context, userID bson.ObjectID) error {
	_, err := r.emailCodes.DeleteOne(ctx, bson.M{"user_id": userID})
	if err != nil {
		return fmt.Errorf("delete email verification code: %w", err)
	}
	return nil
}

var (
	// ErrDuplicatePhone is returned when the phone number is already registered.
	ErrDuplicatePhone = errors.New("phone number already registered")
	// ErrDuplicateEmail is returned when the email is already bound to another account.
	ErrDuplicateEmail = errors.New("email already bound")
	// ErrDuplicateUsername is returned when the username is already taken.
	ErrDuplicateUsername = errors.New("username already taken")
	// ErrUserNotFound is returned when a user document is missing.
	ErrUserNotFound = errors.New("user not found")
	// ErrSessionNotFound is returned when a session cannot be located.
	ErrSessionNotFound = errors.New("session not found")
	// ErrSessionRevoked is returned when the session was already revoked.
	ErrSessionRevoked = errors.New("session revoked")
	// ErrSessionForbidden is returned when a user attempts to use another user's session.
	ErrSessionForbidden = errors.New("session forbidden")
	// ErrSessionConflict is returned on refresh-token hash conflicts.
	ErrSessionConflict = errors.New("session conflict")
)
