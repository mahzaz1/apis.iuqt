// IUQT MongoDB Auth Schema Script
// Similar to an SQL schema file (CREATE TABLE / CREATE INDEX)
//
 // Usage (mongosh):
 //   mongosh "<MONGO_URI>" mongodb_auth_schema.js
 //
 // Or inside mongosh:
 //   use iuqt
 //   load("mongodb_auth_schema.js")

const dbName = "iuqt";
db = db.getSiblingDB(dbName);

print("Using database: " + dbName);

// ------------------------------------------------------------
// Collection: users
// ------------------------------------------------------------
db.createCollection("users");

db.users.createIndex(
  { country_code: 1, phone_number: 1 },
  { unique: true, name: "uniq_country_phone" }
);

db.users.createIndex(
  { email: 1 },
  { unique: true, sparse: true, name: "uniq_email_sparse" }
);

db.users.createIndex(
  { username: 1 },
  { unique: true, sparse: true, name: "uniq_username_sparse" }
);

print("OK: users collection + indexes");

// ------------------------------------------------------------
// Collection: sessions
// ------------------------------------------------------------
db.createCollection("sessions");

db.sessions.createIndex(
  { refresh_token_hash: 1 },
  { unique: true, name: "uniq_refresh_token_hash" }
);

db.sessions.createIndex(
  { user_id: 1 },
  { name: "idx_sessions_user_id" }
);

print("OK: sessions collection + indexes");

// ------------------------------------------------------------
// Collection: email_verification_codes
// ------------------------------------------------------------
db.createCollection("email_verification_codes");

db.email_verification_codes.createIndex(
  { user_id: 1 },
  { unique: true, name: "uniq_email_code_user" }
);

print("OK: email_verification_codes collection + indexes");

print("IUQT auth MongoDB schema applied successfully.");
