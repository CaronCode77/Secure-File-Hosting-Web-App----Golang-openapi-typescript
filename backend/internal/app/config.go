package app

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL string
	JWTSecret   []byte
	Port        int
	UploadDir   string
	CORSOrigin  string
}

func LoadConfig() (Config, error) {
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		return Config{}, errors.New("DATABASE_URL must be set")
	}
	secret := os.Getenv("JWT_SECRET")
	if len([]byte(secret)) < 32 {
		return Config{}, errors.New("JWT_SECRET must be set to at least 32 bytes")
	}
	port := 8000
	if value := os.Getenv("PORT"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 65535 {
			return Config{}, errors.New("PORT must be an integer between 1 and 65535")
		}
		port = parsed
	}
	uploadDir := os.Getenv("UPLOAD_DIR")
	if uploadDir == "" {
		uploadDir = "uploads"
	}
	origin := os.Getenv("CORS_ORIGIN")
	if origin == "" {
		origin = "http://localhost:5173"
	}
	return Config{
		DatabaseURL: databaseURL,
		JWTSecret:   []byte(secret),
		Port:        port,
		UploadDir:   uploadDir,
		CORSOrigin:  origin,
	}, nil
}

func (c Config) Address() string {
	return fmt.Sprintf(":%d", c.Port)
}
