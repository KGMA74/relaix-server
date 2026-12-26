package hub

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// A phone can report itself healthy — SIM ready, signal, battery — and still
// fail every SMS it is handed: a SIM out of credit, an operator blocking it, a
// radio stuck after a modem crash. Health alone keeps it ready, so the
// scheduler goes on feeding it work that fails, one job after another.
//
// The breaker watches outcomes instead. After BreakerThreshold failures in a
// row the device is set aside (open) for a cooldown; once that passes it is
// tried again with a single job (half-open). A success puts it back in the
// rotation; another failure sets it aside again, for twice as long, up to
// BreakerMaxCooldown.
//
// Like the rest of the hub this state is per process and lives in memory: a
// restart gives every phone a clean slate, which is the safe direction to err.

// Outcome is what a finished job says about the device that ran it.
type Outcome int

const (
	// OutcomeSuccess: the device did what it was asked.
	OutcomeSuccess Outcome = iota
	// OutcomeFailure: the device could not do it, for reasons that are its own
	// (no service, radio off, a generic failure from the modem).
	OutcomeFailure
	// OutcomeNeutral: the job ended without saying anything about the device —
	// a USSD menu answered "wrong code", say. It only frees a trial slot.
	OutcomeNeutral
)

// CircuitState names the breaker's position, as the dashboard shows it.
type CircuitState string

const (
	CircuitClosed CircuitState = "closed" // in the rotation
	CircuitOpen   CircuitState = "open"   // set aside until Until
	CircuitTrial  CircuitState = "trial"  // cooldown over, one job at a time
)

// Circuit is a snapshot of one device's breaker.
type Circuit struct {
	State CircuitState
	// Failures counts the failures in a row, the one that opened it included.
	Failures int
	// Until is when an open breaker lets the device be tried again.
	Until time.Time
}

// breaker is the hub's private record for one device. It outlives the
// connection: a phone that reconnects does not get a clean slate by doing so.
type breaker struct {
	failures  int
	openUntil time.Time
	cooldown  time.Duration
	// trialSince is set while a half-open device holds its one trial job.
	trialSince time.Time
}

// tripped reports whether the device has crossed the threshold since its last success.
func (b *breaker) tripped(threshold int) bool {
	return threshold > 0 && b.failures >= threshold
}

func (b *breaker) state(threshold int, now time.Time) CircuitState {
	switch {
	case !b.tripped(threshold):
		return CircuitClosed
	case now.Before(b.openUntil):
		return CircuitOpen
	default:
		return CircuitTrial
	}
}

// allows reports whether the device may be handed a job now.
func (b *breaker) allows(threshold int, trialTimeout time.Duration, now time.Time) bool {
	switch b.state(threshold, now) {
	case CircuitClosed:
		return true
	case CircuitOpen:
		return false
	}
	// Half-open: one job at a time. A trial whose outcome never came back (the
	// job was released or expired) does not hold the slot forever.
	return b.trialSince.IsZero() || now.Sub(b.trialSince) > trialTimeout
}

func (b *breaker) record(o Outcome, opts *Options, now time.Time) (opened bool) {
	b.trialSince = time.Time{}
	switch o {
	case OutcomeSuccess:
		*b = breaker{}
	case OutcomeFailure:
		b.failures++
		if !b.tripped(opts.BreakerThreshold) {
			return false
		}
		if b.cooldown == 0 {
			b.cooldown = opts.BreakerCooldown
		} else {
			b.cooldown = min(2*b.cooldown, opts.BreakerMaxCooldown)
		}
		b.openUntil = now.Add(b.cooldown)
		return true
	}
	return false
}

func (b *breaker) snapshot(threshold int, now time.Time) Circuit {
	c := Circuit{State: b.state(threshold, now), Failures: b.failures}
	if c.State == CircuitOpen {
		c.Until = b.openUntil
	}
	return c
}

// ReportOutcome feeds a finished job's outcome to the device's breaker. It is
// called for every result the device sends, connected or not by then.
func (h *Hub) ReportOutcome(ctx context.Context, deviceID uuid.UUID, o Outcome) error {
	now := h.opts.Now()
	return h.do(ctx, func(map[uuid.UUID]*entry) {
		b := h.breakers[deviceID]
		if b == nil {
			if o != OutcomeFailure {
				return // nothing to remember about a healthy device
			}
			b = &breaker{}
			h.breakers[deviceID] = b
		}
		wasAside := b.tripped(h.opts.BreakerThreshold)
		if b.record(o, &h.opts, now) {
			h.opts.Logger.Warn("hub set a failing device aside",
				"device_id", deviceID, "failures_in_a_row", b.failures, "until", b.openUntil)
		}
		if b.failures == 0 {
			if wasAside {
				h.opts.Logger.Info("hub put a device back in the rotation", "device_id", deviceID)
			}
			delete(h.breakers, deviceID)
		}
	})
}
