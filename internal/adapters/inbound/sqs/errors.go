package sqs

import "errors"

// ErrInvalidMessage identifica mensagens SQS que não podem ser convertidas em ledger.Event.
var ErrInvalidMessage = errors.New("invalid message")

// ErrIgnoredEvent identifica eventos válidos que não geram lançamento contábil.
var ErrIgnoredEvent = errors.New("ignored event")
