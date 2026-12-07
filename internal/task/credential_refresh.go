package task

import (
	"context"
	"errors"

	"biligo/internal/account"
	"biligo/internal/bilibili"
	"biligo/internal/database"
)

// WithCredentialRefresh retries an idempotent scan or download once after the
// account refresh check. Each invocation of the handler reads current credentials.
func WithCredentialRefresh(db *database.DB, client *bilibili.Client, handler Handler) Handler {
	return func(ctx context.Context, job database.Task, report func(int64, int64) error) error {
		err := handler(ctx, job, report)
		if !errors.Is(err, bilibili.ErrCredential) {
			return err
		}
		if _, refreshErr := account.Refresh(ctx, db, client, false); refreshErr != nil {
			return err
		}
		return handler(ctx, job, report)
	}
}
