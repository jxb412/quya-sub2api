package repository

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestQuyaProxyPoolAllocation(t *testing.T) {
	mr := miniredis.RunT(t)
	caches := make([]service.QuyaProxyPoolBinder, 3)
	for i := range caches {
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
		t.Cleanup(func() { _ = rdb.Close() })
		binder, ok := NewGatewayCache(rdb).(service.QuyaProxyPoolBinder)
		require.True(t, ok)
		caches[i] = binder
	}
	urls := []string{"http://secret-user:password@one:81", "https://two:82", "socks5h://three:83"}
	bind := func(node int, account int64, scope, mode, id string, pool []string) string {
		t.Helper()
		got, err := caches[node].BindQuyaProxy(context.Background(), account, scope, mode, id, pool)
		require.NoError(t, err)
		return got
	}
	// Simultaneous first requests through independent processes race on the
	// same binding. They must advance the shared allocation cursor only once.
	const workers = 24
	var wg sync.WaitGroup
	var got [workers]string
	var errs [workers]error
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = caches[i%len(caches)].BindQuyaProxy(context.Background(), 89, "device", "round_robin", "client-secret", urls)
		}()
	}
	wg.Wait()
	for i := range got {
		require.NoError(t, errs[i])
		require.Equal(t, urls[0], got[i])
	}
	require.Equal(t, urls[1], bind(1, 89, "device", "round_robin", "different-device", urls))
	require.Equal(t, urls[2], bind(2, 89, "device", "round_robin", "third-device", urls))
	require.Equal(t, urls[0], bind(1, 89, "device", "round_robin", "fourth-device", urls))
	require.Equal(t, urls[0], bind(0, 91, "device", "round_robin", "third-device", urls))
	require.Equal(t, urls[0], bind(0, 89, "conversation", "round_robin", "third-device", urls))

	reordered := []string{urls[2], "socks5://added:80", urls[1], urls[0]}
	require.Equal(t, urls[0], bind(0, 89, "device", "random", "client-secret", reordered), "keep an existing URL across mode, order and length changes")
	require.Equal(t, urls[2], bind(0, 89, "device", "random", "client-secret", urls[2:]), "rebind removed URL")
	randURL := bind(0, 89, "conversation", "random", "another-thread", urls)
	require.Contains(t, urls, randURL)
	require.Equal(t, randURL, bind(1, 89, "conversation", "random", "another-thread", urls))
	for _, key := range mr.Keys() {
		value, err := mr.Get(key)
		require.NoError(t, err)
		for _, secret := range []string{"client-secret", "secret-user", "password", "another-thread", "://"} {
			require.NotContains(t, key+value, secret)
		}
		require.Positive(t, mr.TTL(key))
	}

	mr.FastForward(quyaProxyPoolBindingTTL - time.Hour)
	require.Equal(t, randURL, bind(1, 89, "conversation", "random", "another-thread", urls))
	mr.FastForward(2 * time.Hour)
	keys := mr.Keys()
	require.Len(t, keys, 1)
	require.True(t, strings.Contains(keys[0], "binding:"))
	require.Equal(t, randURL, bind(2, 89, "conversation", "round_robin", "another-thread", reordered))
	mr.Close()
	gotURL, err := caches[1].BindQuyaProxy(context.Background(), 89, "conversation", "random", "another-thread", urls)
	require.EqualError(t, err, "proxy pool cache unavailable")
	require.Empty(t, gotURL)
}

func TestQuyaProxyPoolResponseContinuationAcrossNodes(t *testing.T) {
	mr := miniredis.RunT(t)
	stores := make([]service.QuyaProxyResponseStore, 2)
	for i := range stores {
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
		t.Cleanup(func() { _ = rdb.Close() })
		store, ok := NewGatewayCache(rdb).(service.QuyaProxyResponseStore)
		require.True(t, ok)
		stores[i] = store
	}
	ctx := t.Context()
	id := "resp_private-upstream"
	identity := proxyCacheDigest("private-client-thread")
	require.NoError(t, stores[0].SetQuyaProxyResponseIdentity(ctx, 14, 42, id, identity))
	got, err := stores[1].GetQuyaProxyResponseIdentity(ctx, 14, 42, id)
	require.NoError(t, err)
	require.Equal(t, identity, got)
	require.NoError(t, stores[1].SetQuyaProxyResponseIdentity(ctx, 14, 42, id, identity))
	require.Error(t, stores[1].SetQuyaProxyResponseIdentity(ctx, 14, 42, id, proxyCacheDigest("different-thread")))
	for _, owner := range [][2]int64{{14, 43}, {13, 42}} {
		got, err := stores[1].GetQuyaProxyResponseIdentity(ctx, owner[0], owner[1], id)
		require.Error(t, err)
		require.Empty(t, got)
		require.Error(t, stores[1].SetQuyaProxyResponseIdentity(ctx, owner[0], owner[1], id, identity))
	}
	got, err = stores[0].GetQuyaProxyResponseIdentity(ctx, 14, 42, id)
	require.NoError(t, err)
	require.Equal(t, identity, got, "conflicting writers cannot replace the initial owner or identity")

	keys := mr.Keys()
	require.Len(t, keys, 1)
	value, err := mr.Get(keys[0])
	require.NoError(t, err)
	require.NotContains(t, keys[0]+value, "private")
	mr.FastForward(quyaProxyPoolBindingTTL + time.Second)
	got, err = stores[1].GetQuyaProxyResponseIdentity(ctx, 14, 42, id)
	require.NoError(t, err)
	require.Empty(t, got)
	mr.Close()
	got, err = stores[1].GetQuyaProxyResponseIdentity(ctx, 14, 42, id)
	require.Error(t, err, "a Redis error must be distinguishable from an expired mapping")
	require.Empty(t, got)
}
