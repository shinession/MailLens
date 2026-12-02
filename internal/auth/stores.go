package auth

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"maillens/internal/config"
)

// Stores are the places the Service keeps what must survive a request: the sessions, the Windows sign-ins that wait for
// their result and the counters of failed sign-ins.
type Stores struct {
	Sessions  SessionStore
	SSOFlows  SSOFlowStore
	Throttles ThrottleStore

	// Shared is true when the stores are in Redis, so that several programs can serve the page and a restart keeps the
	// sessions. Without Redis they are in the memory of this process.
	Shared bool
	// Close releases the connection to Redis; it is never nil.
	Close func()
}

// OpenStores connects to Redis when the settings name a host, and checks the connection with a PING so that a wrong
// address or password is reported at the start, not at the first sign-in. Without a host the stores are kept in the
// memory of the process.
func OpenStores(ctx context.Context, cfg config.Redis, log *slog.Logger) (Stores, error) {
	if strings.TrimSpace(cfg.Host) == "" {
		if log != nil {
			log.Warn("auth.redis.host is empty: the sessions are kept in the memory of this program, so a restart signs everybody out and only one program can serve the page")
		}
		return Stores{
			Sessions: NewMemorySessions(nil), SSOFlows: NewMemorySSOFlows(), Throttles: NewMemoryThrottles(nil),
			Close: func() {},
		}, nil
	}
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.Addr(), Password: cfg.Password, DB: cfg.DB,
		DialTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second,
	})
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := rdb.Ping(pctx).Err(); err != nil {
		_ = rdb.Close()
		// the error may carry the address; it never carries the password, but be sure of it
		msg := err.Error()
		if cfg.Password != "" {
			msg = strings.ReplaceAll(msg, cfg.Password, "***")
		}
		return Stores{}, fmt.Errorf("redis at %s: %s", cfg.Addr(), msg)
	}
	if log != nil {
		log.Info("the sessions are kept in Redis", "addr", cfg.Addr(), "db", cfg.DB)
	}
	return Stores{
		Sessions: NewRedisSessions(rdb), SSOFlows: NewRedisSSOFlows(rdb), Throttles: NewRedisThrottles(rdb),
		Shared: true, Close: func() { _ = rdb.Close() },
	}, nil
}
