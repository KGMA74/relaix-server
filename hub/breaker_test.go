package hub

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/KGMA74/relaix-server/gen/smsgateway/v1"
)

func isReady(t *testing.T, h *Hub, ctx context.Context, id uuid.UUID) bool {
	t.Helper()
	ready, err := h.ListReady(ctx)
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	for _, d := range ready {
		if d.DeviceID == id {
			return true
		}
	}
	return false
}

func circuitOf(t *testing.T, h *Hub, ctx context.Context, id uuid.UUID) Circuit {
	t.Helper()
	d, err := h.Get(ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return d.Circuit
}

func report(t *testing.T, h *Hub, ctx context.Context, id uuid.UUID, o Outcome, times int) {
	t.Helper()
	for range times {
		if err := h.ReportOutcome(ctx, id, o); err != nil {
			t.Fatalf("ReportOutcome: %v", err)
		}
	}
}

func TestBreakerSetsAFailingDeviceAsideThenTriesItAgain(t *testing.T) {
	h, clock, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: 3, BreakerCooldown: time.Minute})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}

	report(t, h, ctx, id, OutcomeFailure, 2)
	if !isReady(t, h, ctx, id) {
		t.Fatal("two failures in a row set the device aside; the threshold is three")
	}

	report(t, h, ctx, id, OutcomeFailure, 1)
	if isReady(t, h, ctx, id) {
		t.Fatal("the third failure in a row did not set the device aside")
	}
	c := circuitOf(t, h, ctx, id)
	if c.State != CircuitOpen || c.Failures != 3 || !c.Until.Equal(clock.now().Add(time.Minute)) {
		t.Fatalf("circuit = %+v, want open for a minute after 3 failures", c)
	}

	clock.advance(time.Minute + time.Second)
	if !isReady(t, h, ctx, id) {
		t.Fatal("the device was not tried again once the cooldown passed")
	}
	if got := circuitOf(t, h, ctx, id).State; got != CircuitTrial {
		t.Fatalf("state after the cooldown = %s, want trial", got)
	}

	// On trial, one job at a time.
	if err := h.SendJob(ctx, id, &v1.ServerMessage{}); err != nil {
		t.Fatalf("SendJob: %v", err)
	}
	if isReady(t, h, ctx, id) {
		t.Fatal("a device on trial was offered a second job before the first came back")
	}

	report(t, h, ctx, id, OutcomeSuccess, 1)
	if !isReady(t, h, ctx, id) {
		t.Fatal("a successful trial did not put the device back in the rotation")
	}
	if got := circuitOf(t, h, ctx, id).State; got != CircuitClosed {
		t.Fatalf("state after a successful trial = %s, want closed", got)
	}
}

func TestBreakerDoublesTheCooldownAfterAFailedTrial(t *testing.T) {
	h, clock, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: 2, BreakerCooldown: time.Minute, BreakerMaxCooldown: 3 * time.Minute})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}

	report(t, h, ctx, id, OutcomeFailure, 2)
	for _, want := range []time.Duration{2 * time.Minute, 3 * time.Minute, 3 * time.Minute} {
		clock.advance(4 * time.Minute) // past any cooldown: on trial
		report(t, h, ctx, id, OutcomeFailure, 1)
		c := circuitOf(t, h, ctx, id)
		if c.State != CircuitOpen || !c.Until.Equal(clock.now().Add(want)) {
			t.Fatalf("after a failed trial: %+v, want open for %s", c, want)
		}
	}
}

func TestBreakerTrialSlotIsFreedWhenItsOutcomeNeverComes(t *testing.T) {
	h, clock, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: 1, BreakerCooldown: time.Minute, BreakerTrialTimeout: 2 * time.Minute})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	report(t, h, ctx, id, OutcomeFailure, 1)
	clock.advance(2 * time.Minute)
	if err := h.SendJob(ctx, id, &v1.ServerMessage{}); err != nil {
		t.Fatalf("SendJob: %v", err)
	}
	if isReady(t, h, ctx, id) {
		t.Fatal("trial slot taken, yet the device is ready")
	}

	// A refusal or a neutral result ends the trial without judging the phone.
	report(t, h, ctx, id, OutcomeNeutral, 1)
	if !isReady(t, h, ctx, id) {
		t.Fatal("a neutral outcome did not free the trial slot")
	}

	if err := h.SendJob(ctx, id, &v1.ServerMessage{}); err != nil {
		t.Fatalf("SendJob: %v", err)
	}
	clock.advance(2*time.Minute + time.Second)
	if !isReady(t, h, ctx, id) {
		t.Fatal("a trial whose outcome never came back held the slot past its timeout")
	}
}

func TestBreakerSurvivesAReconnect(t *testing.T) {
	h, _, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: 2})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	report(t, h, ctx, id, OutcomeFailure, 2)
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register again: %v", err)
	}
	if isReady(t, h, ctx, id) {
		t.Fatal("reconnecting cleared the breaker: a flapping phone would never be set aside")
	}
}

func TestBreakerOff(t *testing.T) {
	h, _, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: -1})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	report(t, h, ctx, id, OutcomeFailure, 50)
	if !isReady(t, h, ctx, id) {
		t.Fatal("with the breaker off, failures set the device aside")
	}
}

func TestSuccessResetsTheCount(t *testing.T) {
	h, _, ctx := start(t, Options{HeartbeatTTL: time.Hour, BreakerThreshold: 3})
	id := uuid.New()
	if _, err := h.Register(ctx, id, healthy()); err != nil {
		t.Fatalf("Register: %v", err)
	}
	report(t, h, ctx, id, OutcomeFailure, 2)
	report(t, h, ctx, id, OutcomeSuccess, 1)
	report(t, h, ctx, id, OutcomeFailure, 2)
	if !isReady(t, h, ctx, id) {
		t.Fatal("failures separated by a success were counted as in a row")
	}
}
