package main

import "time"

type press struct {
	dir    direction
	target focus
	at     time.Time
}

// Only the window thread mutates this queue. Keep the most recent desired
// direction rather than replaying a burst against a later document.
type hotkeyQueue struct {
	active, pending press
}

func (q *hotkeyQueue) busy() bool { return q.active.dir != 0 }

func (q *hotkeyQueue) push(job press) bool {
	if !q.busy() {
		q.active = job
		return true
	}
	q.pending = press{}
	if job.target == q.active.target && job.dir != q.active.dir {
		q.pending = job
	}
	return false
}

func (q *hotkeyQueue) finish(success bool, current focus, now time.Time) bool {
	next := q.pending
	*q = hotkeyQueue{}
	if !success || next.dir == 0 || next.target != current || now.Sub(next.at) > 500*time.Millisecond {
		return false
	}
	q.active = next
	return true
}
