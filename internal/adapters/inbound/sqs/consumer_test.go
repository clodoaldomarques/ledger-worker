package sqs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	coresqs "github.com/clodoaldomarques/core-sdk/pkg/aws/sqs"
	domain "github.com/clodoaldomarques/ledger-worker/internal/core/ledger/domain"
	"github.com/clodoaldomarques/ledger-worker/internal/core/ledger/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const processEntryEvent = `{
	"event_id": "evt-1",
	"event_type": "process_entry",
	"event_data": {
		"account_id": "00000000-0000-4000-8000-000000000001",
		"org_id": "TN-1",
		"correlation_id": "cid-1",
		"processing_code": "101",
		"program_id": 200,
		"impacts": [
			{"balance": "available", "operation": "DEBIT", "amount": 12345678901234567890.123456789},
			{"balance": "savings", "operation": "CREDIT", "amount": 6.25}
		],
		"limits": {},
		"balances": {},
		"version": 1,
		"created_at": "2026-12-19T12:00:00Z"
	},
	"event_date": "2026-12-19T12:00:00Z"
}`

func TestBuildLedgerEvent(t *testing.T) {
	e, err := buildLedgerEvent(&coresqs.Message{MessageID: "msg-1", Body: snsEnvelopeBody(processEntryEvent)})
	require.NoError(t, err)

	assert.Equal(t, "cid-1", e.Cid)
	assert.Equal(t, "TN-1", e.OrgID)
	assert.Equal(t, "00000000-0000-4000-8000-000000000001", e.AccountID)
	assert.Equal(t, int64(200), e.ProgramID)
	assert.Equal(t, "101", e.ProcessingCode)
	assert.Equal(t, "balances", e.Producer)
	assert.Equal(t, "-12345678901234567890.123456789", e.Amounts["available"].String())
	assert.Equal(t, "6.25", e.Amounts["savings"].String())
	assert.NotNil(t, e.Fees)
	assert.Empty(t, e.Fees)
}

func TestBuildLedgerEventRejectsDirectEventEnvelope(t *testing.T) {
	_, err := buildLedgerEvent(&coresqs.Message{MessageID: "msg-1", Body: processEntryEvent})
	require.ErrorIs(t, err, ErrInvalidMessage)
}

func TestBuildLedgerEventIgnoresNonProcessEntryEvents(t *testing.T) {
	for _, eventType := range []string{"create_account", "update_account"} {
		t.Run(eventType, func(t *testing.T) {
			body := snsEnvelopeBody(`{"event_id":"evt-1","event_type":"` + eventType + `","event_data":{}}`)
			_, err := buildLedgerEvent(&coresqs.Message{MessageID: "msg-1", Body: body})
			require.ErrorIs(t, err, ErrIgnoredEvent)
		})
	}
}

func TestBuildLedgerEventInvalid(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "invalid json", body: `{"event_type":`},
		{name: "missing sns type", body: `{"Message":"{}"}`},
		{name: "wrong sns type", body: `{"Type":"SubscriptionConfirmation","Message":"{}"}`},
		{name: "missing sns message", body: `{"Type":"Notification"}`},
		{name: "missing event type", body: snsEnvelopeBody(`{"event_data":{}}`)},
		{name: "missing event data", body: snsEnvelopeBody(`{"event_type":"process_entry"}`)},
		{
			name: "missing account id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "numeric account id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"account_id":100,"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "nil account id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"account_id":"00000000-0000-0000-0000-000000000000","correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "malformed account id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"account_id":"abc","correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "missing correlation id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "missing processing code",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "empty processing code",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"  ","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "missing program id",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","impacts":[{"balance":"available","operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "missing impacts",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200}}`),
		},
		{
			name: "missing impact balance",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"operation":"CREDIT","amount":1}]}}`),
		},
		{
			name: "invalid operation",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"HOLD","amount":1}]}}`),
		},
		{
			name: "missing impact amount",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT"}]}}`),
		},
		{
			name: "invalid impact amount",
			body: snsEnvelopeBody(`{"event_type":"process_entry","event_data":{"correlation_id":"cid-1","processing_code":"101","program_id":200,"impacts":[{"balance":"available","operation":"CREDIT","amount":"abc"}]}}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := buildLedgerEvent(&coresqs.Message{MessageID: "msg-1", Body: tt.body})
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrInvalidMessage)
		})
	}
}

func snsEnvelopeBody(message string) string {
	b, _ := json.Marshal(message)
	return `{"Type":"Notification","MessageId":"sns-1","TopicArn":"arn:aws:sns:us-east-1:000000000000:balances-sns-topic","Message":` + string(b) + `}`
}

type fakeProcessEventUseCase struct {
	calls int
	event domain.Event
	err   error
}

var _ ports.ProcessEventUseCase = (*fakeProcessEventUseCase)(nil)

func (f *fakeProcessEventUseCase) CreateEvent(_ context.Context, e domain.Event) error {
	f.calls++
	f.event = e
	return f.err
}

func TestConsumerHandleUsesProcessEventUseCase(t *testing.T) {
	useCase := &fakeProcessEventUseCase{}
	con := NewConsumer(nil, useCase, nil)

	err := con.Handle(context.Background(), &coresqs.Message{MessageID: "msg-1", Body: snsEnvelopeBody(processEntryEvent)})
	require.NoError(t, err)
	require.Equal(t, 1, useCase.calls)
	assert.Equal(t, "cid-1", useCase.event.Cid)
	assert.Equal(t, "101", useCase.event.ProcessingCode)
	assert.Equal(t, int64(200), useCase.event.ProgramID)
	assert.Equal(t, "-12345678901234567890.123456789", useCase.event.Amounts["available"].String())
	assert.Equal(t, "6.25", useCase.event.Amounts["savings"].String())
}

func TestConsumerHandleAcknowledgesIgnoredEvent(t *testing.T) {
	useCase := &fakeProcessEventUseCase{}
	con := NewConsumer(nil, useCase, nil)

	err := con.Handle(context.Background(), &coresqs.Message{
		MessageID: "msg-1",
		Body:      snsEnvelopeBody(`{"event_id":"evt-1","event_type":"create_account","event_data":{}}`),
	})
	require.NoError(t, err)
	assert.Zero(t, useCase.calls)
}

func TestConsumerHandleDoesNotCallUseCaseForInvalidMessage(t *testing.T) {
	useCase := &fakeProcessEventUseCase{}
	con := NewConsumer(nil, useCase, nil)

	err := con.Handle(context.Background(), &coresqs.Message{MessageID: "msg-1", Body: `{"processing_code":`})
	require.ErrorIs(t, err, ErrInvalidMessage)
	assert.Zero(t, useCase.calls)
}

func TestConsumerHandlePropagatesUseCaseError(t *testing.T) {
	useCase := &fakeProcessEventUseCase{err: errors.New("publish failed")}
	con := NewConsumer(nil, useCase, nil)

	err := con.Handle(context.Background(), &coresqs.Message{MessageID: "msg-1", Body: snsEnvelopeBody(processEntryEvent)})
	require.EqualError(t, err, "publish failed")
	assert.Equal(t, 1, useCase.calls)
}

type fakeCloser struct {
	closed bool
}

func (f *fakeCloser) Close() { f.closed = true }

func TestConsumerCloseClosesInjectedAdapter(t *testing.T) {
	closer := &fakeCloser{}
	con := NewConsumer(nil, &fakeProcessEventUseCase{}, closer)

	con.Close()
	assert.True(t, closer.closed)
}
