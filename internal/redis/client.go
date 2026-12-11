package redis

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// ErrFingerprintNotFound는 session_token이 없거나 만료됐을 때 반환된다.
var ErrFingerprintNotFound = errors.New("fingerprint not found")

type Client struct {
	rdb *redis.Client
}

func NewClient(addr string) *Client {
	rdb := redis.NewClient(&redis.Options{
		Addr: addr,
		// Redis가 멈춰도 요청이 오래 기다리지 않게 한다(Fail-Open).
		DialTimeout:  200 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
	})
	return &Client{rdb: rdb}
}

// ─── 기존 블랙리스트 함수 (그대로 유지) ───────────────────────

func (c *Client) AddBlacklist(ctx context.Context, hash string, duration time.Duration) error {
	return c.rdb.Set(ctx, "blacklist:"+hash, "blocked", duration).Err()
}

func (c *Client) IsBlacklisted(ctx context.Context, hash string) (bool, error) {
	val, err := c.rdb.Get(ctx, "blacklist:"+hash).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return val == "blocked", nil
}

// ─── 새로 추가: fingerprint 임시 저장 ─────────────────────────

// session_token 키로 fingerprint 저장 (TTL 60초)
func (c *Client) StoreFingerprint(ctx context.Context, sessionToken string, data interface{}, ttl time.Duration) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, "fp:"+sessionToken, b, ttl).Err()
}

// session_token 키로 fingerprint 조회
func (c *Client) GetFingerprint(ctx context.Context, sessionToken string, dest interface{}) error {
	val, err := c.rdb.Get(ctx, "fp:"+sessionToken).Result()
	if err == redis.Nil {
		return ErrFingerprintNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(val), dest)
}

// ExtendFingerprint는 fingerprint를 기억하는 시간을 늘린다.
func (c *Client) ExtendFingerprint(ctx context.Context, sessionToken string, ttl time.Duration) error {
	return c.rdb.Expire(ctx, "fp:"+sessionToken, ttl).Err()
}

// 역할 끝난 session_token 삭제
func (c *Client) DeleteFingerprint(ctx context.Context, sessionToken string) error {
	return c.rdb.Del(ctx, "fp:"+sessionToken).Err()
}
