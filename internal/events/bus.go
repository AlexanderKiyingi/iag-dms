package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
)

const (
	SpecVersion = "1.0"
	Source      = "iag.dms"
	TopicOps    = "iag.operations"

	TypeAlertRaised = "dms.alert.raised"
)

type outboxEnqueuer interface {
	Enqueue(ctx context.Context, eventType, key string, payload any) error
}

type Bus struct {
	writer  *kafka.Writer
	enabled bool
	store   outboxEnqueuer
}

type Config struct {
	Brokers []string
	Enabled bool
}

func New(cfg Config) *Bus {
	if !cfg.Enabled || len(cfg.Brokers) == 0 {
		return &Bus{}
	}
	return &Bus{
		enabled: true,
		writer: &kafka.Writer{
			Addr:         kafka.TCP(cfg.Brokers...),
			Topic:        TopicOps,
			Balancer:     &kafka.LeastBytes{},
			RequiredAcks: kafka.RequireAll,
			Transport:    &kafka.Transport{ClientID: Source},
		},
	}
}

func (b *Bus) Enabled() bool { return b != nil && b.enabled }

func (b *Bus) UsesOutbox() bool { return b != nil && b.store != nil }

func (b *Bus) SetOutbox(store outboxEnqueuer) {
	if b == nil {
		return
	}
	b.store = store
}

func (b *Bus) Close() error {
	if b == nil || b.writer == nil {
		return nil
	}
	return b.writer.Close()
}

func ParseBrokers(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type Envelope struct {
	SpecVersion string          `json:"specversion"`
	ID          string          `json:"id"`
	Source      string          `json:"source"`
	Type        string          `json:"type"`
	Data        json.RawMessage `json:"data"`
}

// ErrNoOutbox: there is nowhere to keep a message until it is delivered.
var ErrNoOutbox = errors.New("events are switched off, so the message was not stored")

// PublishStored puts an event in the outbox and says so if it could not. For a
// message that must arrive (money), where Publish's best effort is not enough.
func (b *Bus) PublishStored(ctx context.Context, eventType, key string, data any) error {
	if !b.Enabled() || b.store == nil {
		return ErrNoOutbox
	}
	body, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return b.store.Enqueue(ctx, eventType, key, Envelope{SpecVersion: SpecVersion, ID: uuid.NewString(), Source: Source, Type: eventType, Data: body})
}

func (b *Bus) Publish(ctx context.Context, eventType string, data any) error {
	if b == nil || !b.enabled {
		return nil
	}
	body, err := json.Marshal(data)
	if err != nil {
		return err
	}
	env := Envelope{
		SpecVersion: SpecVersion,
		ID:          uuid.NewString(),
		Source:      Source,
		Type:        eventType,
		Data:        body,
	}
	key := eventKeyFromData(data, env.ID)
	if b.store != nil {
		if err := b.store.Enqueue(ctx, eventType, key, env); err != nil {
			slog.Warn("dms event enqueue failed", "type", eventType, "err", err)
		}
		return nil
	}
	return b.writeEnvelope(ctx, env, key)
}

// DispatchOutbox writes a pre-serialized outbox envelope to Kafka.
func (b *Bus) DispatchOutbox(ctx context.Context, eventType, eventKey string, payload []byte) error {
	if b == nil || !b.enabled || b.writer == nil {
		return nil
	}
	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return fmt.Errorf("decode outbox payload: %w", err)
	}
	if env.Type == "" {
		env.Type = eventType
	}
	if env.ID == "" {
		env.ID = uuid.NewString()
	}
	if env.Source == "" {
		env.Source = Source
	}
	if env.SpecVersion == "" {
		env.SpecVersion = SpecVersion
	}
	key := eventKey
	if key == "" {
		key = env.ID
	}
	return b.writeEnvelope(ctx, env, key)
}

func (b *Bus) writeEnvelope(ctx context.Context, env Envelope, key string) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if err := b.writer.WriteMessages(ctx, kafka.Message{
		Key:   []byte(key),
		Value: raw,
		Headers: []kafka.Header{
			{Key: "ce-type", Value: []byte(env.Type)},
			{Key: "ce-source", Value: []byte(env.Source)},
		},
	}); err != nil {
		slog.Warn("kafka publish", "type", env.Type, "err", err)
		return err
	}
	return nil
}

// PublishAlert emits dms.alert.raised on iag.operations for the
// notifications policy consumer, using the shared
// {channel,recipient,templateId,variables} envelope.
func (b *Bus) PublishAlert(ctx context.Context, channel, recipient, templateID string, variables map[string]string, key string) {
	b.PublishAlertTo(ctx, channel, "", recipient, templateID, variables, key)
}

// PublishAlertTo addresses a logical audience ("approvals.dms") whose
// recipients an administrator maintains centrally, falling back to recipient
// until that audience is routed. Prefer it wherever the destination is a desk
// rather than a specific person.
func (b *Bus) PublishAlertTo(ctx context.Context, channel, audience, recipient, templateID string, variables map[string]string, key string) {
	if b == nil || !b.Enabled() || templateID == "" {
		return
	}
	if recipient == "" && audience == "" {
		warnNoNotifyRecipient()
		return
	}
	vars := map[string]any{}
	for k, v := range variables {
		vars[k] = v
	}
	if channel == "" {
		channel = defaultNotifyChannel()
	}
	data := map[string]any{
		"channel":    channel,
		"recipient":  recipient,
		"templateId": templateID,
		"variables":  vars,
	}
	if audience != "" {
		data["audience"] = audience
	}
	_ = b.Publish(ctx, TypeAlertRaised, data)
}

// defaultNotifyChannel is the channel for an alert that names none. Every
// such alert uses dms.alert, which exists only on email, so NOTIFY_CHANNEL set
// to anything else failed every one of them at the notifications service.
func defaultNotifyChannel() string {
	if ch := strings.TrimSpace(os.Getenv("NOTIFY_CHANNEL")); ch != "" && ch != "email" {
		notifyChannelOnce.Do(func() {
			slog.Warn("NOTIFY_CHANNEL ignored: dms.alert is an email template", "NOTIFY_CHANNEL", ch)
		})
	}
	return "email"
}

var notifyChannelOnce sync.Once

// DefaultNotifyRecipient is the fallback recipient (ops/finance desk).
func DefaultNotifyRecipient() string {
	return strings.TrimSpace(os.Getenv("NOTIFY_DEFAULT_RECIPIENT"))
}

func eventKeyFromData(data any, fallback string) string {
	if m, ok := data.(map[string]any); ok {
		if id, ok := m["id"].(string); ok && id != "" {
			return id
		}
	}
	return fallback
}

var notifyRecipientWarnOnce sync.Once

// warnNoNotifyRecipient logs once when an alert is dropped for want of a
// recipient. Without it an unset NOTIFY_DEFAULT_RECIPIENT is indistinguishable
// from "no alerts were raised": the emitter returns early, nothing reaches the
// notifications service, and no error appears anywhere.
func warnNoNotifyRecipient() {
	notifyRecipientWarnOnce.Do(func() {
		slog.Warn("dms alert dropped: no recipient and NOTIFY_DEFAULT_RECIPIENT is unset; dms.alert.raised events will not be emitted")
	})
}
