package topic

// 迁移自根（tl2013 波1，topic 状态操作预算）；分层归属=域服务。

import "context"

// The transaction and its legacy mirror share this budget, after cold-open
// and reconciliation complete. Tests inject a context to verify that boundary.
func newTopicOperationContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), topicStateOperationTimeout)
}
