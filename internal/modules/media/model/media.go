package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Media category values.
const (
	CategoryImage    = "image"
	CategoryVideo    = "video"
	CategoryAudio    = "audio"
	CategoryDocument = "document"
)

// Storage provider values.
const (
	StorageProviderLocal = "local"
)

// Media purpose values.
const (
	// PurposeProfile marks an upload as a user avatar. Any authenticated user may read it.
	PurposeProfile = "profile"
)

// Media is uploaded file metadata stored in MongoDB.
// Binary content lives in the configured storage provider, not in MongoDB.
// Internal storage location fields use json:"-" so accidental JSON encoding
// never exposes filesystem paths to clients.
type Media struct {
	ID               bson.ObjectID `bson:"_id,omitempty" json:"id"`
	OwnerID          bson.ObjectID `bson:"owner_id" json:"owner_id"`
	Category         string        `bson:"category" json:"category"`
	Purpose          string        `bson:"purpose,omitempty" json:"purpose,omitempty"`
	OriginalFilename string        `bson:"original_filename" json:"original_filename,omitempty"`
	StoredFilename   string        `bson:"stored_filename" json:"-"`
	MIMEType         string        `bson:"mime_type" json:"mime_type"`
	FileSize         int64         `bson:"file_size" json:"file_size"`
	StorageProvider  string        `bson:"storage_provider" json:"storage_provider"`
	StoragePath      string        `bson:"storage_path" json:"-"`
	CreatedAt        time.Time     `bson:"created_at" json:"created_at"`
}
