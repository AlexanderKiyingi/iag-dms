package consumer

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/segmentio/kafka-go"

	"github.com/iag/dms/backend/internal/store"
)

type FinanceConfig struct {
	Brokers []string
	GroupID string
	Topic   string
}

// Finance consumes iag.finance and keeps Finance's customer credit holds, so
// new orders for a held customer can be refused (FINANCE_CREDIT_HOLD_ENABLED).
type Finance struct {
	reader *kafka.Reader
	repo   *store.Repository
}

func NewFinance(cfg FinanceConfig, repo *store.Repository) *Finance {
	return &Finance{
		reader: kafka.NewReader(kafka.ReaderConfig{
			Brokers: cfg.Brokers, GroupID: cfg.GroupID, Topic: cfg.Topic,
			MinBytes: 1, MaxBytes: 10e6,
		}),
		repo: repo,
	}
}

func (c *Finance) Run(ctx context.Context) error {
	slog.Info("dms finance consumer started", "topic", c.reader.Config().Topic, "group", c.reader.Config().GroupID)
	for {
		msg, err := c.reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Warn("dms finance consumer fetch", "err", err)
			time.Sleep(time.Second)
			continue
		}
		if err := c.Handle(ctx, msg.Value); err != nil {
			slog.Warn("dms finance consumer handle", "err", err)
		} else if err := c.reader.CommitMessages(ctx, msg); err != nil {
			slog.Warn("dms finance consumer commit", "err", err)
		}
	}
}

func (c *Finance) Close() error {
	if c.reader == nil {
		return nil
	}
	return c.reader.Close()
}

// Handle applies one iag.finance envelope. Other event types are ignored.
func (c *Finance) Handle(ctx context.Context, raw []byte) error {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil // not an envelope; retrying cannot help
	}
	if env.Type != store.CreditHoldType && env.Type != store.CreditReleasedType {
		return nil
	}
	changed, err := c.repo.ApplyFinanceCreditEvent(ctx, env.ID, env.Type, env.Data)
	if err != nil {
		return err
	}
	if changed {
		if _, err := c.repo.AppendAudit(ctx, "InboundEvent", env.Type+" "+env.ID, "kafka-consumer"); err != nil {
			slog.Error("dms finance consumer audit entry not recorded", "type", env.Type, "err", err)
		}
	}
	return nil
}
