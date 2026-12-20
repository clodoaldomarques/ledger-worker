variable "balances-topic-arn" {
  type    = string
  default = "arn:aws:sns:us-east-1:000000000000:balances-sns-topic"
}

resource "aws_sqs_queue" "balance-sqs-queue" {
  name = "balance-sqs-queue"
}

resource "aws_sqs_queue" "balance-sqs-dlq-queue" {
  name = "balance-sqs-dlq-queue"
}

resource "aws_sns_topic_subscription" "balance-sqs-balances-sns-subscription" {
  topic_arn           = var.balances-topic-arn
  protocol            = "sqs"
  endpoint            = aws_sqs_queue.balance-sqs-queue.arn
  filter_policy       = jsonencode({ event_type = ["process_entry"] })
  filter_policy_scope = "MessageBody"
}
