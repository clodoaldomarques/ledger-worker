package sqs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	coresqs "github.com/clodoaldomarques/core-sdk/pkg/aws/sqs"
	"github.com/clodoaldomarques/core-sdk/pkg/otel/tracer"
	"github.com/clodoaldomarques/core-sdk/pkg/zap/logger"
	domain "github.com/clodoaldomarques/ledger-worker/internal/core/ledger/domain"
	"github.com/clodoaldomarques/ledger-worker/internal/core/ledger/ports"
	"github.com/shopspring/decimal"
)

// Client é a dependência de transporte injetada pela raiz de composição.
type Client interface {
	Start() error
	Health() error
}

// Closer representa o adaptador de saída cujo ciclo de vida é encerrado pela raiz.
type Closer interface {
	Close()
}

var _ ports.HealthChecker = (*Consumer)(nil)

type Consumer struct {
	client  Client
	closer  Closer
	useCase ports.ProcessEventUseCase
}

func NewConsumer(client Client, useCase ports.ProcessEventUseCase, closer Closer) *Consumer {
	return &Consumer{
		client:  client,
		closer:  closer,
		useCase: useCase,
	}
}

func (con *Consumer) Start() error {
	return con.client.Start()
}

func (con *Consumer) Health() error {
	return con.client.Health()
}

func (con *Consumer) Close() {
	if con.closer != nil {
		con.closer.Close()
	}
}

// Handle é o handler entregue ao cliente SQS na raiz de composição.
func (con *Consumer) Handle(ctx context.Context, msg *coresqs.Message) error {
	span, ctx := tracer.NewSpanFromContext(ctx, "Message::Handler", map[string]any{
		"MessageID": msg.MessageID,
		"Body":      msg.Body,
	})
	defer span.End()

	e, err := buildLedgerEvent(msg)
	if err != nil {
		if errors.Is(err, ErrIgnoredEvent) {
			span.AddEvent("event ignored", map[string]any{
				"MessageID": msg.MessageID,
				"reason":    err.Error(),
			})
			logger.Info(ctx, "event ignored", logger.Fields{
				"MessageID": msg.MessageID,
				"reason":    err.Error(),
			})
			return nil
		}
		span.AddEvent(err.Error(), map[string]any{
			"MessageID": msg.MessageID,
			"Body":      msg.Body,
		})
		return err
	}

	if err := con.useCase.CreateEvent(ctx, e); err != nil {
		span.AddEvent(err.Error(), map[string]any{
			"Cid":            e.Cid,
			"OrgID":          e.OrgID,
			"ProgramID":      e.ProgramID,
			"AccountID":      e.AccountID,
			"ProcessingCode": e.ProcessingCode,
		})
		span.SetError(err)
		logger.Error(ctx, err.Error(), logger.Fields{
			"Cid":            e.Cid,
			"OrgID":          e.OrgID,
			"ProgramID":      e.ProgramID,
			"AccountID":      e.AccountID,
			"ProcessingCode": e.ProcessingCode,
		})
		return err
	}

	return nil
}

func buildLedgerEvent(msg *coresqs.Message) (domain.Event, error) {
	body, err := unwrapSNS(msg.Body)
	if err != nil {
		return domain.Event{}, fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}

	var envelope EventEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return domain.Event{}, fmt.Errorf("%w: invalid JSON: %v", ErrInvalidMessage, err)
	}

	if strings.TrimSpace(envelope.EventType) == "" {
		return domain.Event{}, fmt.Errorf("%w: event_type is required", ErrInvalidMessage)
	}
	if envelope.EventType != "process_entry" {
		return domain.Event{}, fmt.Errorf("%w: event_type %q does not generate ledger entries", ErrIgnoredEvent, envelope.EventType)
	}
	if len(envelope.EventData) == 0 {
		return domain.Event{}, fmt.Errorf("%w: event_data is required", ErrInvalidMessage)
	}

	var payload ProcessEntryEvent
	if err := json.Unmarshal(envelope.EventData, &payload); err != nil {
		return domain.Event{}, fmt.Errorf("%w: invalid event_data: %v", ErrInvalidMessage, err)
	}

	return buildProcessEntryEvent(payload)
}

func unwrapSNS(body string) ([]byte, error) {
	var sns snsEnvelope
	if err := json.Unmarshal([]byte(body), &sns); err != nil {
		return nil, fmt.Errorf("invalid SNS envelope: %v", err)
	}
	if sns.Type != "Notification" {
		return nil, fmt.Errorf("invalid SNS envelope: type must be Notification")
	}
	if strings.TrimSpace(sns.Message) == "" {
		return nil, fmt.Errorf("invalid SNS envelope: message is required")
	}
	return []byte(sns.Message), nil
}

func buildProcessEntryEvent(p ProcessEntryEvent) (domain.Event, error) {
	if strings.TrimSpace(p.CorrelationID) == "" {
		return domain.Event{}, fmt.Errorf("%w: correlation_id is required", ErrInvalidMessage)
	}
	if strings.TrimSpace(p.ProcessingCode) == "" {
		return domain.Event{}, fmt.Errorf("%w: processing_code is required", ErrInvalidMessage)
	}
	accountID, err := domain.ParseAccountID(p.AccountID)
	if err != nil {
		return domain.Event{}, fmt.Errorf("%w: account_id must be a valid UUID", ErrInvalidMessage)
	}
	if p.ProgramID <= 0 {
		return domain.Event{}, fmt.Errorf("%w: program_id must be greater than zero", ErrInvalidMessage)
	}

	amounts, err := buildAmountsFromImpacts(p.Impacts)
	if err != nil {
		return domain.Event{}, err
	}

	return domain.Event{
		// Producer identifies the event origin so configs can pick a different
		// calculation for the same processing_code (e.g. balances vs regular).
		Producer:       "balances",
		OrgID:          p.OrgID,
		AccountID:      accountID,
		ProgramID:      p.ProgramID,
		Cid:            p.CorrelationID,
		ProcessingCode: p.ProcessingCode,
		Amounts:        amounts,
		Fees:           map[string]decimal.Decimal{},
	}, nil
}

func buildAmountsFromImpacts(impacts []ImpactEvent) (map[string]decimal.Decimal, error) {
	if len(impacts) == 0 {
		return nil, fmt.Errorf("%w: impacts is required", ErrInvalidMessage)
	}

	amounts := make(map[string]decimal.Decimal, len(impacts))
	for i, impact := range impacts {
		balance := strings.TrimSpace(impact.Balance)
		if balance == "" {
			return nil, fmt.Errorf("%w: impacts[%d].balance is required", ErrInvalidMessage, i)
		}
		if impact.Amount == nil {
			return nil, fmt.Errorf("%w: impacts[%d].amount is required", ErrInvalidMessage, i)
		}

		value := *impact.Amount
		switch strings.ToUpper(strings.TrimSpace(impact.Operation)) {
		case "CREDIT":
			// Crédito aumenta o saldo; o valor permanece positivo.
		case "DEBIT":
			value = value.Neg()
		default:
			return nil, fmt.Errorf("%w: impacts[%d].operation must be CREDIT or DEBIT", ErrInvalidMessage, i)
		}

		amounts[balance] = amounts[balance].Add(value)
	}
	return amounts, nil
}
