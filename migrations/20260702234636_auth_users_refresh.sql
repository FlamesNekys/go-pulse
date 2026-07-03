-- Create "refresh_tokens" table
CREATE TABLE "refresh_tokens" (
 "id" text NOT NULL,
 "user_id" text NULL,
 "token_hash" text NULL,
 "family_id" text NULL,
 "parent_id" text NULL,
 "expires_at" timestamptz NULL,
 "used_at" timestamptz NULL,
 "revoked_at" timestamptz NULL,
 "created_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_refresh_tokens_expires_at" to table: "refresh_tokens"
CREATE INDEX "idx_refresh_tokens_expires_at" ON "refresh_tokens" ("expires_at");
-- Create index "idx_refresh_tokens_family_id" to table: "refresh_tokens"
CREATE INDEX "idx_refresh_tokens_family_id" ON "refresh_tokens" ("family_id");
-- Create index "idx_refresh_tokens_token_hash" to table: "refresh_tokens"
CREATE UNIQUE INDEX "idx_refresh_tokens_token_hash" ON "refresh_tokens" ("token_hash");
-- Create index "idx_refresh_tokens_user_id" to table: "refresh_tokens"
CREATE INDEX "idx_refresh_tokens_user_id" ON "refresh_tokens" ("user_id");
-- Create "users" table
CREATE TABLE "users" (
 "id" text NOT NULL,
 "provider" text NULL,
 "subject" text NULL,
 "email" text NULL,
 "display_name" text NULL,
 "created_at" timestamptz NULL,
 "updated_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_users_email" to table: "users"
CREATE INDEX "idx_users_email" ON "users" ("email");
-- Create index "uniq_provider_subject" to table: "users"
CREATE UNIQUE INDEX "uniq_provider_subject" ON "users" ("provider", "subject");
