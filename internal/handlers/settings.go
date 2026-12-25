package handlers

import (
	"os"
	"strings"

	"github.com/alvor-technologies/iag-platform-go/settings"

	"github.com/iag/dms/backend/internal/config"
	"github.com/iag/dms/backend/internal/events"
)

// hiddenSettings are variables this service reads that IAG Admin does not
// list: secrets it must never show and platform plumbing (ports, audiences,
// topics, migrations, seed data) nobody should change from a settings page.
// settings_test.go fails when the code reads a variable that is in neither list.
var hiddenSettings = []string{
	"ENVIRONMENT", "APP_ENV", "SERVICE_NAME", "PORT", "ADDR", "LOG_LEVEL", "LOG_FORMAT",
	"DATABASE_URL", "AUTO_MIGRATE", "STORE_MODE", "MEMORY_FIXTURE", "SEED_ON_EMPTY",
	"JWT_ISSUER", "JWKS_URL", "AUDIENCE", "AUTH_TOKEN_URL", "GATEWAY_API_PREFIX",
	"SERVICE_CLIENT_ID", "SERVICE_CLIENT_SECRET",
	"CONSUMER_TOPIC", "CONSUMER_GROUP_ID", "OPERATIONS_CONSUMER_TOPIC", "OPERATIONS_CONSUMER_GROUP_ID",
	"FINANCE_TOPIC", "FINANCE_CONSUMER_GROUP_ID",
	"S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY",
	// Ignored by the code: every alert goes out by email.
	"NOTIFY_CHANNEL",
}

// SettingsRegistry describes Distribution's settings for IAG Admin
// (GET /v1/admin/settings).
func SettingsRegistry(c config.Config) *settings.Registry {
	return settings.New("iag-dms",
		// Approvals
		settings.Setting{
			Key: "APPROVAL_CHAINS_FROM_DB", Group: "Approvals", Kind: settings.Bool, Default: "false",
			Label:       "Use the approval chains set in IAG Admin",
			Description: "Approvals follow the chains admins edit in IAG Admin (who approves, in what order, above which amounts), each record keeping the chain version it started on. Off: the built-in rules apply. Turn on one service at a time after a rehearsal.",
			Critical:    true,
			Current:     func() any { return c.ApprovalChainsFromDB },
		},

		// Customer credit
		settings.Setting{
			Key: "FINANCE_CREDIT_HOLD_ENABLED", Group: "Customer credit", Kind: settings.Bool, Default: "false",
			Label:       "Refuse new orders for customers Finance has put on hold",
			Description: "Follows Finance's credit holds and refuses a new order for a held customer. Off: holds are ignored.",
			Critical:    true,
			ConnectsTo:  "finance",
			Needs: []settings.Need{
				{Tool: "finance", Key: "CREDIT_LIMITS_ENABLED", Value: "true", Why: "Finance only holds customers when credit limits are on"},
			},
			Current: func() any { return c.FinanceCreditHoldEnabled },
		},
		settings.Setting{
			Key: "FINANCE_CREDIT_CHECK_ENABLED", Group: "Customer credit", Kind: settings.Bool, Default: "false",
			Label:       "Ask Finance before refusing an over-limit order",
			Description: "A customer held only for being over the credit limit is checked with Finance, which can let a single order through. Off: such orders are refused. Needs Finance's address.",
			Critical:    true,
			ConnectsTo:  "finance",
			Needs: []settings.Need{
				{Tool: "finance", Key: "CREDIT_LIMITS_ENABLED", Value: "true", Why: "Finance's credit check only answers when credit limits are on"},
			},
			Current: func() any { return c.FinanceCreditCheckEnabled },
		},

		// Events
		settings.Setting{
			Key: "EVENT_BUS_ENABLED", Group: "Events", Kind: settings.Bool, Default: "false",
			Label:       "Publish events",
			Description: "Announce orders, deliveries and alerts on the event bus for other tools to follow. Off: other tools are not told.",
			Current:     func() any { return c.EventBusEnabled },
		},
		settings.Setting{
			Key: "CONSUMER_ENABLED", Group: "Events", Kind: settings.Bool, Default: "false",
			Label:       "Follow outlet changes from CRM",
			Description: "Listen to CRM's events so outlets stay in step with it. Off: outlets are not synced.",
			ConnectsTo:  "crm",
			Current:     func() any { return c.ConsumerEnabled },
		},
		settings.Setting{
			Key: "OPERATIONS_CONSUMER_ENABLED", Group: "Events", Kind: settings.Bool, Default: "false",
			Label:       "Follow operations events",
			Description: "Listen to the operations event stream (deliveries and stock). Off: those events are ignored.",
			Current:     func() any { return c.OperationsConsumerEnabled },
		},

		// Alerts and links
		settings.Setting{
			Key: "NOTIFY_DEFAULT_RECIPIENT", Group: "Alerts", Kind: settings.Text,
			Label:       "Send Distribution alerts to",
			Description: "The desk that gets alerts nobody else is routed. Unset: those alerts are not sent.",
			Current:     func() any { return events.DefaultNotifyRecipient() },
		},
		settings.Setting{
			Key: "APP_PUBLIC_URL", Group: "Alerts", Kind: settings.Address,
			Label:       "Distribution web app address",
			Description: "Used for the link in report e-mails. Unset: the e-mail carries no link.",
			Current:     func() any { return strings.TrimRight(strings.TrimSpace(os.Getenv("APP_PUBLIC_URL")), "/") },
		},

		// Attachments
		settings.Setting{
			Key: "S3_ENDPOINT", Group: "Attachments", Kind: settings.Address,
			Label:       "File storage address",
			Description: "S3-compatible bucket for attachments. Unset: files go to the service's local folder, which is lost on redeploy.",
			Current:     func() any { return c.S3Endpoint },
		},
		settings.Setting{
			Key: "S3_BUCKET", Group: "Attachments", Kind: settings.Text,
			Label:   "File storage bucket",
			Current: func() any { return c.S3Bucket },
		},
		settings.Setting{
			Key: "S3_REGION", Group: "Attachments", Kind: settings.Text, Default: "auto",
			Label:   "File storage region",
			Current: func() any { return c.S3Region },
		},
		settings.Setting{
			Key: "S3_USE_SSL", Group: "Attachments", Kind: settings.Bool, Default: "true",
			Label:       "Use a secure connection to file storage",
			Description: "Only a literal \"false\" turns it off.",
			Current:     func() any { return c.S3UseSSL },
		},
		settings.Setting{
			Key: "FILE_STORAGE_DIR", Group: "Attachments", Kind: settings.Text, Default: "./data/attachments",
			Label:       "Local attachment folder",
			Description: "Used only when file storage above is not set.",
			Current:     func() any { return c.FileStorageDir },
		},

		// Connections
		settings.Setting{
			Key: "FINANCE_URL", Group: "Connections", Kind: settings.Address, ConnectsTo: "finance",
			Label:       "Finance address",
			Description: "Read customers and run credit checks here. Unset: Finance is not called.",
			Current:     func() any { return c.FinanceURL },
		},
		settings.Setting{
			Key: "KAFKA_BROKERS", Group: "Connections", Kind: settings.Address,
			Label: "Event bus", Current: func() any { return c.KafkaBrokers },
		},
		settings.Setting{
			Key: "PUBLIC_API_URL", Group: "Connections", Kind: settings.Address,
			Label: "This service's public address", Current: func() any { return c.PublicAPIURL },
		},
		settings.Setting{
			Key: "CORS_ALLOWED_ORIGINS", Group: "Connections", Kind: settings.List,
			Label:       "Web apps allowed to call Distribution",
			Description: "Older names CORS_ALLOW_ORIGIN, CORS_ORIGIN, ALLOWED_ORIGINS and CORS_ORIGINS are read too.",
			Current:     func() any { return c.CORSOrigin },
		},
	)
}
