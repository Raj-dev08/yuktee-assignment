package lib

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisLock struct {
	client *redis.Client
}

func NewRedisLock(client *redis.Client) *RedisLock {
	return &RedisLock{
		client: client,
	}
}

func (l *RedisLock) Acquire(
	ctx context.Context,
	key string,
	token string,
	ttl time.Duration,
) (bool, error) {
	return l.client.SetNX(
		ctx,
		key,
		token,
		ttl,
	).Result()
}

var releaseScript = redis.NewScript(`
	if redis.call("GET", KEYS[1]) == ARGV[1] then
		return redis.call("DEL", KEYS[1])
	end

	return 0
`)

func (l *RedisLock) Release(
	ctx context.Context,
	key string,
	token string,
) error {
	_, err := releaseScript.Run(
		ctx,
		l.client,
		[]string{key},
		token,
	).Result()

	return err
}

var ownsScript = redis.NewScript(`
	if redis.call("GET", KEYS[1]) == ARGV[1] then
		return 1
	end

	return 0
`)

func (l *RedisLock) Owns(
	ctx context.Context,
	key string,
	token string,
) (bool, error) {
	result, err := ownsScript.Run(
		ctx,
		l.client,
		[]string{key},
		token,
	).Int()

	if err != nil {
		return false, err
	}

	return result == 1, nil
}
