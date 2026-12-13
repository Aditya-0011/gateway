package db

import (
	"context"
	"errors"
	"time"

	"gateway/internal/crypto"

	"github.com/bytedance/sonic"
	driver "github.com/redis/go-redis/v9"
)

const (
	authorizationTTL    = 10 * time.Minute
	authorizationPrefix = "oauth:request:"
	clientMetadataTTL   = 10 * time.Minute
	clientMetadataKey   = "oauth:client:"
)

var ErrNotFound = errors.New("not found")

func (s *Store) SaveAuthorization(ctx context.Context, request any) (string, error) {
	id, err := crypto.NewSessionKey()
	if err != nil {
		return "", err
	}
	id = "r_" + id
	return id, s.setJSON(ctx, authorizationPrefix+crypto.HashSHA256(id), request, authorizationTTL)
}

func (s *Store) GetAuthorization(ctx context.Context, id string, out any) error {
	return s.getJSON(ctx, authorizationPrefix+crypto.HashSHA256(id), out)
}

func (s *Store) DeleteAuthorization(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	return s.client.Del(ctx, authorizationPrefix+crypto.HashSHA256(id)).Err()
}

func (s *Store) CacheClientMetadata(ctx context.Context, clientID string, client any) error {
	return s.setJSON(ctx, clientMetadataKey+crypto.HashSHA256(clientID), client, clientMetadataTTL)
}

func (s *Store) GetClientMetadata(ctx context.Context, clientID string, out any) error {
	return s.getJSON(ctx, clientMetadataKey+crypto.HashSHA256(clientID), out)
}

func (s *Store) setJSON(ctx context.Context, key string, value any, ttl time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	data, err := sonic.Marshal(value)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, key, data, ttl).Err()
}

func (s *Store) getJSON(ctx context.Context, key string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	data, err := s.client.Get(ctx, key).Bytes()
	if errors.Is(err, driver.Nil) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return sonic.Unmarshal(data, out)
}
