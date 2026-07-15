package domain

import "errors"

// Sentinel-ошибки домена. Транспортный слой маппит их в HTTP-коды
// (errors.Is), не зная деталей хранилища.
var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrValidation   = errors.New("validation failed")
	ErrUnauthorized = errors.New("unauthorized")
	// ErrIdentityTaken — identity уже привязана к ДРУГОМУ аккаунту.
	ErrIdentityTaken = errors.New("identity already linked to another account")
	// ErrLastIdentity — нельзя отвязать последний способ входа (лок-аут).
	ErrLastIdentity = errors.New("cannot unlink the last identity")
	// ErrSameAccount — цель слияния совпадает с текущим аккаунтом (сливать нечего).
	ErrSameAccount = errors.New("same account")
)
