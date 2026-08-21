package lib

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

func NewPostgres(ctx context.Context, connectionString string) (*pgxpool.Pool, error) {
	fmt.Println("connecting to postgres", connectionString)
	return pgxpool.New(ctx, connectionString)
}
