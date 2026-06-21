package domain

import "errors"

// Sentinel-ошибки домена. Транспортный слой маппит их в HTTP-коды
// (errors.Is), не зная деталей хранилища.
var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrValidation   = errors.New("validation failed")
	ErrUnauthorized = errors.New("unauthorized")
)
