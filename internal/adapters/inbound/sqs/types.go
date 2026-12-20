package sqs

import (
	"encoding/json"

	"github.com/shopspring/decimal"
)

// snsEnvelope representa o envelope entregue pelo SNS na fila SQS.
type snsEnvelope struct {
	Type      string `json:"Type"`
	MessageID string `json:"MessageId"`
	TopicArn  string `json:"TopicArn"`
	Message   string `json:"Message"`
}

// EventEnvelope é o contrato publicado pela balances-api no tópico SNS.
type EventEnvelope struct {
	EventID   string          `json:"event_id"`
	EventType string          `json:"event_type"`
	EventData json.RawMessage `json:"event_data"`
	EventDate string          `json:"event_date"`
}

// ProcessEntryEvent é o event_data de um evento process_entry.
type ProcessEntryEvent struct {
	AccountID      int64         `json:"account_id"`
	OrgID          string        `json:"org_id"`
	CorrelationID  string        `json:"correlation_id"`
	ProcessingCode string        `json:"processing_code"`
	ProgramID      int64         `json:"program_id"`
	Impacts        []ImpactEvent `json:"impacts"`
}

// ImpactEvent representa um impacto de saldo aplicado pelo balances-api.
type ImpactEvent struct {
	Balance   string           `json:"balance"`
	Operation string           `json:"operation"`
	Amount    *decimal.Decimal `json:"amount"`
	Rules     []string         `json:"rules,omitempty"`
}
