package link

import (
	"context"
	"crypto/tls"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPairTrustedLifecycle(t *testing.T) {
	dir := t.TempDir()
	idPath := filepath.Join(dir, "identity.json")
	srvStore := LoadTrustStore(filepath.Join(dir, "mac_trusted.json"))
	cliStore := LoadTrustStore(filepath.Join(dir, "win_trusted.json"))

	srvCfg, err := LoadOrCreateServerTLS(idPath)
	if err != nil {
		t.Fatal(err)
	}

	handshake := func(cfg *tls.Config, serverStore, clientStore *TrustStore, allow bool) (srvTrusted, cliTrusted bool, asks int32, err error) {
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return false, false, 0, e
		}
		defer ln.Close()
		var askCount atomic.Int32
		done := make(chan error, 1)
		go func() {
			raw, e := ln.Accept()
			if e != nil {
				done <- e
				return
			}
			defer raw.Close()
			c := tls.Server(raw, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tr, e := PairTrusted(ctx, c, true, serverStore, func(context.Context, string) bool {
				askCount.Add(1)
				return allow
			})
			srvTrusted = tr
			done <- e
		}()

		raw, e := net.Dial("tcp4", ln.Addr().String())
		if e != nil {
			return false, false, 0, e
		}
		defer raw.Close()
		c := tls.Client(raw, ClientTLS())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cliTrusted, e = PairTrusted(ctx, c, false, clientStore, func(context.Context, string) bool {
			askCount.Add(1)
			return allow
		})
		se := <-done
		if e == nil {
			e = se
		}
		return srvTrusted, cliTrusted, askCount.Load(), e
	}

	// 1. First pairing requires both sides to confirm.
	st, ct, asks, err := handshake(srvCfg, srvStore, cliStore, true)
	if err != nil || st || ct || asks != 2 {
		t.Fatalf("first pair: st=%v ct=%v asks=%d err=%v", st, ct, asks, err)
	}

	// 2. Reload persisted identity & trust stores (simulating app restart on both ends).
	srvCfg2, err := LoadOrCreateServerTLS(idPath)
	if err != nil {
		t.Fatal(err)
	}
	srvStore2 := LoadTrustStore(filepath.Join(dir, "mac_trusted.json"))
	cliStore2 := LoadTrustStore(filepath.Join(dir, "win_trusted.json"))

	st, ct, asks, err = handshake(srvCfg2, srvStore2, cliStore2, false)
	if err != nil || !st || !ct || asks != 0 {
		t.Fatalf("trusted reconnect should succeed without prompts: st=%v ct=%v asks=%d err=%v", st, ct, asks, err)
	}

	// 3. Different server identity must NOT silently bypass confirmation.
	otherCfg, err := LoadOrCreateServerTLS(filepath.Join(dir, "other_id.json"))
	if err != nil {
		t.Fatal(err)
	}
	st, ct, asks, err = handshake(otherCfg, srvStore2, cliStore2, true)
	if err != nil || st || ct || asks != 2 {
		t.Fatalf("new server identity must re-pair: st=%v ct=%v asks=%d err=%v", st, ct, asks, err)
	}
}
