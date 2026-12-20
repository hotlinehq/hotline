package opamp

import (
	"time"

	"github.com/onsi/ginkgo/v2"
)

// RetryWebSocketAfter shortens the wait before WebSocket is tried again,
// for agents connected in the rest of one test.
func RetryWebSocketAfter(d time.Duration) {
	before := retryWebSocket
	retryWebSocket = d
	ginkgo.DeferCleanup(func() { retryWebSocket = before })
}
