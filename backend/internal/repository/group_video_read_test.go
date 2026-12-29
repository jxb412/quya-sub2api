package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupVideoReadPostgres(t *testing.T) {
	db, groups, _ := groupDegradePostgres(t)
	_, err := db.Exec("ALTER TABLE settings ADD COLUMN id BIGSERIAL")
	require.NoError(t, err)
	ctx := t.Context()
	repo := &settingRepository{client: groups.client}
	a, b := service.NewSettingService(repo, nil), service.NewSettingService(repo, nil)
	initial, err := a.GetGroupVideoRead(ctx, 20)
	require.NoError(t, err)
	require.Equal(t, service.GroupVideoReadPolicy{Enabled: true}, initial)
	zero := 0.0
	first, err := a.UpdateGroupVideoRead(ctx, 20, service.GroupVideoReadPolicy{RateMultiplier: &zero})
	require.NoError(t, err)
	require.Equal(t, int64(1), first.Revision)
	_, err = b.UpdateGroupVideoRead(ctx, 20, initial)
	require.Error(t, err)
	loaded, err := b.GetGroupVideoRead(ctx, 20)
	require.NoError(t, err)
	require.Equal(t, first, loaded)
	other, err := b.GetGroupVideoRead(ctx, 21)
	require.NoError(t, err)
	require.Equal(t, initial, other)
	loaded.RateMultiplier, loaded.Enabled = nil, true
	updated, err := b.UpdateGroupVideoRead(ctx, 20, loaded)
	require.NoError(t, err)
	require.Equal(t, int64(2), updated.Revision)
	wrong := "stale"
	for _, prev := range []*string{nil, &wrong} {
		ok, err := repo.CompareAndSwapGroupVideoRead(ctx, 20, prev, "bad")
		require.NoError(t, err)
		require.False(t, ok)
	}
	_, err = db.Exec("UPDATE groups SET platform='anthropic' WHERE id=21")
	require.NoError(t, err)
	_, err = a.UpdateGroupVideoRead(ctx, 21, initial)
	require.Error(t, err)
	_, err = db.Exec("UPDATE groups SET deleted_at=now() WHERE id=20")
	require.NoError(t, err)
	_, err = a.UpdateGroupVideoRead(ctx, 20, updated)
	require.Error(t, err)
}
