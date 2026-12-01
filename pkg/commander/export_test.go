package commander

import "time"

// SetNowFn overrides the button clock source for deterministic unit tests.
func (b *Button) SetNowFn(fn func() time.Time) {
	b.Mu.Lock()
	defer b.Mu.Unlock()
	b.nowFn = fn
}
