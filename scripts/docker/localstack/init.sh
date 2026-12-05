#!/bin/bash
# Provisiona as filas SQS usadas pelo ledger-worker no LocalStack local.
# Idempotente: pode rodar novamente quando o container for reiniciado.
set -euo pipefail

DLQ_URL="$(awslocal sqs create-queue --queue-name balance-sqs-dlq-queue --query QueueUrl --output text)"
DLQ_ARN="$(awslocal sqs get-queue-attributes \
  --queue-url "$DLQ_URL" \
  --attribute-names QueueArn \
  --query 'Attributes.QueueArn' \
  --output text)"

QUEUE_URL="$(awslocal sqs create-queue --queue-name balance-sqs-queue --query QueueUrl --output text)"
awslocal sqs set-queue-attributes \
  --queue-url "$QUEUE_URL" \
  --attributes "{\"RedrivePolicy\":\"{\\\"deadLetterTargetArn\\\":\\\"$DLQ_ARN\\\",\\\"maxReceiveCount\\\":\\\"10\\\"}\"}" >/dev/null

echo "localstack-init: ledger-worker pronto"
