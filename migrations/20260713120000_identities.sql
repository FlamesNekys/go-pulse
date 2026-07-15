-- identities: несколько способов входа на один аккаунт (google/github/email/telegram).
CREATE TABLE "identities" (
  "id" text NOT NULL,
  "user_id" text NOT NULL,
  "provider" text NOT NULL,
  "subject" text NOT NULL,
  "email" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
CREATE UNIQUE INDEX "uniq_identities_provider_subject" ON "identities" ("provider", "subject");
CREATE INDEX "idx_identities_user_id" ON "identities" ("user_id");

-- нормализация канонического email до включения уникальности
UPDATE "users" SET "email" = lower(btrim("email")) WHERE "email" IS NOT NULL;
UPDATE "users" SET "email" = '' WHERE "email" IS NULL;
ALTER TABLE "users" ALTER COLUMN "email" SET DEFAULT '';
ALTER TABLE "users" ALTER COLUMN "email" SET NOT NULL;

-- перенос существующих связок (provider, subject) в identities
INSERT INTO "identities" ("id", "user_id", "provider", "subject", "email", "created_at", "updated_at")
SELECT gen_random_uuid()::text, "id", "provider",
       CASE WHEN "provider" = 'email' THEN lower(btrim("subject")) ELSE "subject" END,
       "email", "created_at", "updated_at"
FROM "users"
WHERE coalesce("provider", '') <> '';

-- users: провайдер-колонки уходят, канон — identities
DROP INDEX IF EXISTS "uniq_provider_subject";
DROP INDEX IF EXISTS "idx_users_email";
ALTER TABLE "users" DROP COLUMN IF EXISTS "provider";
ALTER TABLE "users" DROP COLUMN IF EXISTS "subject";

-- дубли email (созданные до линковки) оставляют email только за старейшим аккаунтом,
-- иначе уникальный индекс не встанет; данные дублей не удаляются
UPDATE "users" u SET "email" = ''
WHERE u."email" <> ''
  AND EXISTS (
    SELECT 1 FROM "users" older
    WHERE older."email" = u."email" AND older."created_at" < u."created_at"
  );

CREATE UNIQUE INDEX "uniq_users_email" ON "users" ("email") WHERE email <> '';
