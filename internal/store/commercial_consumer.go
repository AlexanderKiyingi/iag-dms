package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ApplyCommercialEvent updates DMS state from an iag.commercial envelope and
// reports whether anything changed, so the consumer audits only real changes:
// CRM re-announces outlet links on a relink, and repeats must stay quiet.
func (r *Repository) ApplyCommercialEvent(ctx context.Context, eventID, eventType string, raw json.RawMessage) (bool, error) {
	if r.pool == nil {
		return false, nil
	}
	var data map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &data)
	}
	switch eventType {
	case "crm.deal.won":
		return true, r.applyCRMDealWon(ctx, eventID, data)
	case "crm.lead.converted":
		return true, r.applyCRMLeadConverted(ctx, eventID, data)
	case "crm.outlet.synced":
		return r.applyCRMOutletSynced(ctx, eventID, data)
	default:
		return false, nil
	}
}

func (r *Repository) applyCRMDealWon(ctx context.Context, eventID string, data map[string]any) error {
	dealID := stringField(data, "deal_id", "dealId", "id")
	account := stringField(data, "account", "account_name", "accountName")
	amount := strings.TrimSpace(stringField(data, "amount", "value") + " " + stringField(data, "currency"))
	// The hint is shown on the signals board: name the deal by its number
	// (DL-0001), never by the CRM's database id.
	detail := joinHint("Deal won", account, amount)
	if ref := stringField(data, "deal_ref", "dealRef"); ref != "" {
		detail = joinHint("Deal "+ref+" won", account, amount)
	}
	return r.insertCommercialSignal(ctx, eventID, "commercial", dealID, account, "deal.won", "high", detail)
}

func (r *Repository) applyCRMLeadConverted(ctx context.Context, eventID string, data map[string]any) error {
	leadID := stringField(data, "lead_id", "leadId", "id")
	name := stringField(data, "name", "company", "account")
	label := name
	if label == "" {
		label = stringField(data, "deal_ref", "dealRef")
	}
	detail := "Lead converted — assign beat coverage"
	if label != "" {
		detail = fmt.Sprintf("Lead converted · %s — assign beat coverage", label)
	}
	return r.insertCommercialSignal(ctx, eventID, "commercial", leadID, name, "lead.converted", "medium", detail)
}

// applyCRMOutletSynced records which CRM outlet record stands for a DMS
// outlet. CRM announces new outlets, and every outlet on a relink, so only a
// change to crm_ref writes anything or raises a signal; a repeat is a no-op.
func (r *Repository) applyCRMOutletSynced(ctx context.Context, eventID string, data map[string]any) (bool, error) {
	// crm_ref is the CRM outlet record. Older CRM payloads only had the
	// account id, which is still accepted.
	crmRef := stringField(data, "crm_ref", "crmRef", "crm_outlet_id", "crm_account_id", "account_id", "accountId")
	dmsRef := stringField(data, "dms_ref", "dmsRef", "outlet_id", "outletId", "id")
	if dmsRef == "" || crmRef == "" {
		return false, nil
	}
	var name string
	err := r.pool.QueryRow(ctx, `
		UPDATE dms_outlets SET crm_ref = $2
		WHERE id = $1 AND crm_ref IS DISTINCT FROM $2
		RETURNING name
	`, dmsRef, crmRef).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // unknown outlet, or already linked to this CRM record
	}
	if err != nil {
		return false, err
	}
	if name == "" {
		name = stringField(data, "name", "outlet_name", "outletName")
	}
	detail := fmt.Sprintf("Outlet %s linked to its CRM record", name)
	return true, r.insertCommercialSignal(ctx, eventID, "bridge", dmsRef, name, "outlet.synced", "medium", detail)
}

func joinHint(head string, parts ...string) string {
	out := head
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out += " · " + p
		}
	}
	return out
}

// signalID derives a stable id from the event that produced the signal.
//
// This used to mint a fresh uuid on every call, which made the ON CONFLICT
// below unreachable: a redelivered event inserted another row rather than
// colliding with the one it already wrote. There is no dedupe table in this
// consumer, so redelivery is the normal case after any handler failure, and
// duplicate signals accumulated for the same fact.
//
// An event with no id keeps the old random behaviour — nothing else identifies
// it, so it cannot be recognised on the way back round.
func signalID(eventID string) string {
	if strings.TrimSpace(eventID) == "" {
		return "SIG-" + strings.ToUpper(uuid.NewString()[:8])
	}
	sum := sha256.Sum256([]byte(eventID))
	return "SIG-" + strings.ToUpper(hex.EncodeToString(sum[:])[:8])
}

func (r *Repository) insertCommercialSignal(ctx context.Context, eventID, kind, entityID, entityName, signalType, strength, hint string) error {
	if r.pool == nil {
		return nil
	}
	id := signalID(eventID)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO dms_signals (id, kind, entity_id, entity_name, signal_type, strength, action_hint, observed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
		ON CONFLICT (id) DO NOTHING
	`, id, kind, entityID, entityName, signalType, strength, hint)
	return err
}

func stringField(data map[string]any, keys ...string) string {
	if data == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := data[k]; ok {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return strings.TrimSpace(t)
				}
			case float64:
				return fmt.Sprintf("%.0f", t)
			}
		}
	}
	return ""
}
