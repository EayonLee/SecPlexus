// Package input 管理接入协议配置、令牌及启停状态。
package input

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

// ErrInvalid 表示接入配置或状态不满足协议约束。
var ErrInvalid = errors.New("invalid input settings")

// Settings 保存创建时选择的协议及专有参数。
type Settings struct {
	Protocol          enum.InputProtocol
	Port              uint16
	Brokers           []string
	Topic, Credential string
	StartPosition     enum.KafkaStartPosition
}

// Configuration 描述存储的接入设置。HTTP 令牌只以摘要存在。
type Configuration struct {
	Port          uint16                  `json:"port,omitempty"`
	Brokers       []string                `json:"brokers,omitempty"`
	Topic         string                  `json:"topic,omitempty"`
	Credential    string                  `json:"credential,omitempty"`
	StartPosition enum.KafkaStartPosition `json:"start_position,omitempty"`
	TokenDigest   string                  `json:"token_sha256,omitempty"`
	Retention     *RawRetention           `json:"raw_retention,omitempty"`
}

var topicName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,249}$`)

func issueToken() (string, string) {
	var bytes [32]byte
	rand.Read(bytes[:])
	token := hex.EncodeToString(bytes[:])
	digest := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(digest[:])
}

func (s Settings) prepare() (Configuration, string, error) {
	var c Configuration
	switch s.Protocol {
	case enum.InputHTTP:
		token, digest := issueToken()
		c.TokenDigest = digest
		return c, token, nil
	case enum.InputSyslog:
		if s.Port == 0 {
			return c, "", ErrInvalid
		}
		c.Port = s.Port
	case enum.InputKafka:
		if !topicName.MatchString(s.Topic) || s.Topic == "." || s.Topic == ".." || len(s.Brokers) < 1 || len(s.Brokers) > 16 || (s.Credential != "" && !kafka.ValidCredentialName(s.Credential)) {
			return c, "", ErrInvalid
		}
		for _, broker := range s.Brokers {
			host, port, err := net.SplitHostPort(broker)
			number, e := strconv.ParseUint(port, 10, 16)
			if err != nil || host == "" || strings.ContainsAny(host, " /?#@\t\n\r") || e != nil || number == 0 {
				return c, "", ErrInvalid
			}
		}
		c.StartPosition = s.StartPosition
		if c.StartPosition == "" {
			c.StartPosition = enum.KafkaSinceCreated
		}
		if c.StartPosition != enum.KafkaSinceCreated && c.StartPosition != enum.KafkaEarliest {
			return c, "", ErrInvalid
		}
		c.Brokers, c.Topic, c.Credential = s.Brokers, s.Topic, s.Credential
	default:
		return c, "", ErrInvalid
	}
	return c, "", nil
}

func validName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 100 && !strings.ContainsRune(name, 0)
}

func validRetention(r *RawRetention) bool {
	return r == nil || (r.Days >= 1 && r.Days <= 365 && r.MaxBytes >= 1 && r.MaxBytes <= 512*1024)
}

// Create 保存新的接入及可选规则绑定，HTTP 令牌仅在创建成功时返回。
func Create(ctx context.Context, store *repository.Store, name string, settings Settings, id *uuid.UUID, version *int64, r *RawRetention) (repository.Input, string, error) {
	name = strings.TrimSpace(name)
	if !validName(name) || !validRetention(r) || id == nil && version != nil {
		return repository.Input{}, "", ErrInvalid
	}
	config, token, err := settings.prepare()
	if err != nil {
		return repository.Input{}, "", err
	}
	config.Retention = r
	data, err := json.Marshal(config)
	if err != nil {
		return repository.Input{}, "", err
	}
	item, err := store.CreateInput(ctx, uuid.New(), settings.Protocol, repository.InputWrite{Name: name, RuleID: id, Configuration: data, Enabled: id != nil}, version)
	if err != nil {
		return repository.Input{}, "", err
	}
	return item, token, nil
}

// Change 保留未指定的配置，仅对显式轮换签发新令牌。
type Change struct {
	Name           *string
	RuleID         *uuid.UUID
	Version        *int64
	Unbind, Rotate bool
	Enabled        *bool
	Retention      *RawRetention
}

// Update 在同一事务的当前接入版本上应用局部更新。
func (u Change) Update(ctx context.Context, store *repository.Store, id uuid.UUID) (repository.Input, string, error) {
	if u.Unbind && u.RuleID != nil || u.RuleID == nil && u.Version != nil || !validRetention(u.Retention) {
		return repository.Input{}, "", ErrInvalid
	}
	var token string
	item, err := store.ChangeInput(ctx, id, u.RuleID, u.Version, func(row repository.Input) (repository.InputWrite, error) {
		w := repository.InputWrite{Name: row.Name, RuleID: row.ParsingRuleID, Enabled: row.Enabled, Rotate: u.Rotate}
		if u.Name != nil {
			w.Name = strings.TrimSpace(*u.Name)
			if !validName(w.Name) {
				return w, ErrInvalid
			}
		}
		if u.Unbind {
			w.RuleID = nil
			w.Enabled = false
		} else if u.RuleID != nil {
			w.RuleID = u.RuleID
		}
		if u.Enabled != nil {
			w.Enabled = *u.Enabled
		}
		if w.Enabled && w.RuleID == nil || u.Rotate && row.Protocol != enum.InputHTTP {
			return w, ErrInvalid
		}
		var c Configuration
		if err := json.Unmarshal(row.Configuration, &c); err != nil {
			return w, err
		}
		if u.Retention != nil {
			c.Retention = u.Retention
		}
		if u.Rotate {
			token, c.TokenDigest = issueToken()
		}
		data, err := json.Marshal(c)
		w.Configuration = data
		return w, err
	})
	if err != nil {
		return repository.Input{}, "", err
	}
	return item, token, nil
}
