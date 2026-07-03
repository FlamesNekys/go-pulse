-- Create "categories" table
CREATE TABLE "categories" (
 "id" text NOT NULL,
 "user_id" text NULL,
 "name" text NULL,
 "color" text NULL,
 "position" bigint NULL,
 "created_at" timestamptz NULL,
 "updated_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_categories_user_id" to table: "categories"
CREATE INDEX "idx_categories_user_id" ON "categories" ("user_id");
