-- Create "completions" table
CREATE TABLE "completions" (
 "id" text NOT NULL,
 "habit_id" text NULL,
 "user_id" text NULL,
 "local_date" text NULL,
 "value" bigint NULL DEFAULT 1,
 "status" text NULL,
 "note" text NULL,
 "client_id" text NULL,
 "created_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_completions_user_id" to table: "completions"
CREATE INDEX "idx_completions_user_id" ON "completions" ("user_id");
-- Create index "idx_habit_date" to table: "completions"
CREATE INDEX "idx_habit_date" ON "completions" ("habit_id");
-- Create index "uniq_habit_date" to table: "completions"
CREATE UNIQUE INDEX "uniq_habit_date" ON "completions" ("habit_id", "local_date");
-- Create "habits" table
CREATE TABLE "habits" (
 "id" text NOT NULL,
 "user_id" text NULL,
 "title" text NULL,
 "emoji" text NULL,
 "color" text NULL,
 "category_id" text NULL,
 "frequency_kind" text NULL,
 "frequency_payload" text NULL,
 "target_count" bigint NULL DEFAULT 1,
 "position" bigint NULL,
 "archived_at" timestamptz NULL,
 "created_at" timestamptz NULL,
 "updated_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_habits_user_id" to table: "habits"
CREATE INDEX "idx_habits_user_id" ON "habits" ("user_id");
