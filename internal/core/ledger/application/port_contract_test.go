package ledger

import (
	"context"
	"errors"
	"testing"

	domain "github.com/clodoaldomarques/ledger-worker/internal/core/ledger/domain"
	"github.com/clodoaldomarques/ledger-worker/internal/core/ledger/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakePublisher struct {
	events []domain.Event
	err    error
}

var _ ports.LedgerEventPublisher = (*fakePublisher)(nil)

func (f *fakePublisher) CreateEvent(_ context.Context, e domain.Event) error {
	f.events = append(f.events, e)
	return f.err
}

// TestService_CreateEventWithFakePublisher executa o mesmo contrato da suíte com
// um fake da porta de saída, sem depender do adaptador HTTP.
func TestService_CreateEventWithFakePublisher(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want func(t *testing.T, err error)
	}{
		{
			name: "success",
			want: func(t *testing.T, err error) {
				assert.NoError(t, err)
			},
		},
		{
			name: "error",
			err:  errors.New("wrong event"),
			want: func(t *testing.T, err error) {
				assert.EqualError(t, err, "wrong event")
			},
		},
	}

	event := fakeEvent()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publisher := &fakePublisher{err: tt.err}
			svc := New(publisher)

			err := svc.CreateEvent(context.Background(), event)
			tt.want(t, err)
			require.Equal(t, []domain.Event{event}, publisher.events)
		})
	}
}

func TestServiceCreateEventRejectsInvalidAccountIDWithoutCallingPublisher(t *testing.T) {
	cases := map[string]string{
		"missing":   "",
		"numeric":   "123",
		"nil uuid":  "00000000-0000-0000-0000-000000000000",
		"malformed": "not-a-uuid",
	}
	for name, accountID := range cases {
		t.Run(name, func(t *testing.T) {
			publisher := &fakePublisher{}
			svc := New(publisher)
			event := fakeEvent()
			event.AccountID = accountID
			err := svc.CreateEvent(context.Background(), event)
			require.ErrorIs(t, err, domain.ErrInvalidAccountID)
			assert.Empty(t, publisher.events)
		})
	}
}

func TestServiceCreateEventNormalizesAccountID(t *testing.T) {
	publisher := &fakePublisher{}
	svc := New(publisher)
	event := fakeEvent()
	event.AccountID = "6F1C3A52-9D1E-4F0B-8A5C-2B7E4C1D9F30"
	require.NoError(t, svc.CreateEvent(context.Background(), event))
	require.Len(t, publisher.events, 1)
	assert.Equal(t, "6f1c3a52-9d1e-4f0b-8a5c-2b7e4c1d9f30", publisher.events[0].AccountID)
}
