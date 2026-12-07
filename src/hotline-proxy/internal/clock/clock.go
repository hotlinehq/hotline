// Package clock holds the proxy's clock: the time and the waits, which
// tests replace with a clock they move. It is its own package so the proxy
// and the notary share one.
package clock

import "time"

// Clock tells the time and waits.
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a wait started by Clock.AfterFunc.
type Timer interface {
	Stop() bool
}
