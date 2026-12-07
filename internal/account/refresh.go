package account

import (
	"context"
	"errors"
	"time"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

type RefreshResult struct {
	Credential bilibili.Credential
	Present    bool
	Rotated    bool
}

func Refresh(ctx context.Context, db *database.DB, client *bilibili.Client, force bool) (RefreshResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	refresh, err := db.BeginCredentialRefresh(ctx)
	if err != nil {
		return RefreshResult{}, &bilibili.RefreshError{Stage: "storage", Err: err}
	}
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = db.ReleaseCredentialRefresh(release, refresh)
	}()

	result := RefreshResult{Credential: refresh.Credential, Present: refresh.Present}
	if !refresh.Present || !refresh.Credential.Complete() {
		return result, &bilibili.RefreshError{Stage: "field_check", Err: bilibili.ErrCredential}
	}
	if refresh.OldToken == "" {
		if refresh.Credential.ACTimeValue == "" {
			return result, &bilibili.RefreshError{Stage: "field_check", Err: errors.New("缺少 ac_time_value")}
		}
		next, err := client.RotateCredential(ctx, refresh.Credential, force)
		if err != nil || next == nil {
			return result, err
		}
		stage, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		err = db.StageRefreshedCredential(stage, &refresh, next)
		cancel()
		if err != nil {
			return result, &bilibili.RefreshError{Stage: "storage", Err: err}
		}
	}
	result.Credential = refresh.Credential
	result.Rotated = true
	if err := client.ConfirmCredential(ctx, refresh.Credential, refresh.OldToken); err != nil {
		return result, err
	}
	receipt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := db.FinishCredentialRefresh(receipt, refresh); err != nil {
		return result, &bilibili.RefreshError{Stage: "storage", Err: err}
	}
	return result, nil
}
