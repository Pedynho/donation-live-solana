package app

// Signal is a non-blocking wake-up: many Notify calls collapse into one.
type Signal struct{ ch chan struct{} }

// NewSignal makes a Signal.
func NewSignal() *Signal { return &Signal{ch: make(chan struct{}, 1)} }

// Notify wakes the waiter without blocking.
func (s *Signal) Notify() {
	select {
	case s.ch <- struct{}{}:
	default:
	}
}

// C is the channel to wait on.
func (s *Signal) C() <-chan struct{} { return s.ch }
