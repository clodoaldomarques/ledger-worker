#!/bin/bash
# Provisiona a fila SQS usada pelo ledger-worker e assina a fila no tópico de
# eventos da balances-api (somente process_entry, envelope SNS).
# Idempotente: pode rodar novamente quando o container for reiniciado.
set -euo pipefail

TOPIC_ARN="$(awslocal sns create-topic --name balances-sns-topic --query TopicArn --output text)"

DLQ_URL="$(awslocal sqs create-queue --queue-name balance-sqs-dlq-queue --query QueueUrl --output text)"
DLQ_ARN="$(awslocal sqs get-queue-attributes \
  --queue-url "$DLQ_URL" \
  --attribute-names QueueArn \
  --query 'Attributes.QueueArn' \
  --output text)"

QUEUE_URL="$(awslocal sqs create-queue --queue-name balance-sqs-queue --query QueueUrl --output text)"
QUEUE_ARN="$(awslocal sqs get-queue-attributes \
  --queue-url "$QUEUE_URL" \
  --attribute-names QueueArn \
  --query 'Attributes.QueueArn' \
  --output text)"

awslocal sqs set-queue-attributes \
  --queue-url "$QUEUE_URL" \
  --attributes "{\"RedrivePolicy\":\"{\\\"deadLetterTargetArn\\\":\\\"$DLQ_ARN\\\",\\\"maxReceiveCount\\\":\\\"10\\\"}\"}" >/dev/null

EXISTING="$(awslocal sns list-subscriptions-by-topic \
  --topic-arn "$TOPIC_ARN" \
  --query "Subscriptions[?Endpoint=='$QUEUE_ARN'].SubscriptionArn" \
  --output text)"
if [ -n "$EXISTING" ] && [ "$EXISTING" != "None" ]; then
  awslocal sns unsubscribe --subscription-arn "$EXISTING" >/dev/null
fi

awslocal sns subscribe \
  --topic-arn "$TOPIC_ARN" \
  --protocol sqs \
  --notification-endpoint "$QUEUE_ARN" \
  --attributes '{"FilterPolicy":"{\"event_type\":[\"process_entry\"]}","FilterPolicyScope":"MessageBody"}' >/dev/null

echo "localstack-init: ledger-worker pronto"
