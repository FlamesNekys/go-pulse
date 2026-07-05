-- Create "habit_shares" table
CREATE TABLE "habit_shares" (
 "id" text NOT NULL,
 "user_id" text NULL,
 "habit_id" text NULL,
 "created_at" timestamptz NULL,
 PRIMARY KEY ("id")
);
-- Create index "idx_habit_shares_user_id" to table: "habit_shares"
CREATE INDEX "idx_habit_shares_user_id" ON "habit_shares" ("user_id");
-- Create index "uniq_share_user_habit" to table: "habit_shares"
CREATE UNIQUE INDEX "uniq_share_user_habit" ON "habit_shares" ("user_id", "habit_id");
