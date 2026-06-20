package config

import (
	"os"
	"time"
)

type Config struct {
	Env             string
	HTTPAddr        string
	ShutdownTimeout time.Duration
}

func Load() Config {
	return Config{
		Env:             getStr("PULSE_ENV", "dev"),
		HTTPAddr:        getStr("PULSE_HTTP_ADDR", ":8080"),
		ShutdownTimeout: 10 * time.Second,
	}
}

func getStr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}
