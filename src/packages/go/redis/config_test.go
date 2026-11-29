package redis_test

import (
	"testing"

	redisconn "github.com/EayonLee/SecPlexus/src/packages/go/redis"
)

func TestRedisOptions(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1", "cache.example"} {
		c := redisconn.Config{Host: host, Port: 16379, User: "cache user", Password: "p@ss:/?#", DB: 7, TLS: true}
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
		o := c.Options()
		if o.TLSConfig == nil || o.TLSConfig.ServerName != host || o.Username != c.User || o.Password != c.Password || o.DB != 7 {
			t.Fatal("Redis driver options do not match configuration")
		}
		if host == "::1" && o.Addr != "[::1]:16379" {
			t.Fatal("invalid IPv6 endpoint")
		}
	}
	if o := (redisconn.Config{Host: "localhost", Port: 6379}).Options(); o.Username != "" || o.Password != "" || o.DB != 0 || o.TLSConfig != nil {
		t.Fatal("unexpected authentication or TLS")
	}
}

func TestRedisRejectsInvalidConnection(t *testing.T) {
	for _, c := range []redisconn.Config{{Host: "", Port: 6379}, {Host: "redis://cache", Port: 6379}, {Host: "cache:6380", Port: 6379}, {Host: "cache", Port: 65536}, {Host: "cache", Port: 6379, DB: -1}} {
		if c.Validate() == nil {
			t.Fatal("invalid connection accepted")
		}
	}
}
