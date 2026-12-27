package scheduler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	v1 "github.com/KGMA74/relaix-server/gen/smsgateway/v1"
	"github.com/KGMA74/relaix-server/hub"
	"github.com/KGMA74/relaix-server/policy"
	"github.com/KGMA74/relaix-server/store"
	"github.com/KGMA74/relaix-server/store/storetest"
)

// fakeHub records what the scheduler pushed and can be told to reject sends.
type fakeHub struct {
	mu       sync.Mutex
	ready    []hub.DeviceState
	sent     map[uuid.UUID][]*v1.ServerMessage
	sendErr  map[uuid.UUID]error
	listErr  error
	sendCall int
}

func newFakeHub(deviceIDs ...uuid.UUID) *fakeHub {
	h := &fakeHub{
		sent:    make(map[uuid.UUID][]*v1.ServerMessage),
		sendErr: make(map[uuid.UUID]error),
	}
	for _, id := range deviceIDs {
		h.ready = append(h.ready, hub.DeviceState{DeviceID: id})
	}
	return h
}

func (h *fakeHub) ListReady(context.Context) ([]hub.DeviceState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listErr != nil {
		return nil, h.listErr
	}
	return append([]hub.DeviceState(nil), h.ready...), nil
}

func (h *fakeHub) SendJob(_ context.Context, deviceID uuid.UUID, msg *v1.ServerMessage) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sendCall++
	if err := h.sendErr[deviceID]; err != nil {
		return err
	}
	h.sent[deviceID] = append(h.sent[deviceID], msg)
	return nil
}

func (h *fakeHub) sentTo(deviceID uuid.UUID) []*v1.ServerMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*v1.ServerMessage(nil), h.sent[deviceID]...)
}

func (h *fakeHub) totalSent() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, msgs := range h.sent {
		n += len(msgs)
	}
	return n
}

var testNow = time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)

func newScheduler(t *testing.T, st store.Store, h Hub, opts Options) *Scheduler {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return testNow }
	}
	opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(st, h, opts)
}

func ptr[T any](v T) *T { return &v }

// phone is an enabled device of the default account, known to the store.
func phone(st *storetest.Store) uuid.UUID {
	return st.SeedDevice(&store.Device{Enabled: true}).ID
}

func TestTickAssignsPendingJob(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+33600000000", Body: "hi", Mode: store.ModeQueued})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobAssigned {
		t.Errorf("status = %q, want %q", got.Status, store.JobAssigned)
	}
	if got.AssignedDeviceID == nil || *got.AssignedDeviceID != dev {
		t.Errorf("assigned device = %v, want %v", got.AssignedDeviceID, dev)
	}
	if got.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", got.Attempts)
	}

	msgs := h.sentTo(dev)
	if len(msgs) != 1 {
		t.Fatalf("sent %d messages, want 1", len(msgs))
	}
	if id := msgs[0].GetSendSmsJob().GetJobId(); id != job.ID.String() {
		t.Errorf("pushed job id = %q, want %q", id, job.ID)
	}
	if body := msgs[0].GetSendSmsJob().GetBody(); body != "hi" {
		t.Errorf("pushed body = %q, want %q", body, "hi")
	}
}

func TestTickHonoursPriority(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	// One job per tick, so the order the scheduler picks is observable.
	s := newScheduler(t, st, h, Options{BatchSize: 1})

	low := st.SeedJob(&store.Job{Recipient: "+1", Body: "low", Mode: store.ModeQueued, Priority: 1, CreatedAt: testNow.Add(-time.Hour)})
	high := st.SeedJob(&store.Job{Recipient: "+2", Body: "high", Mode: store.ModeQueued, Priority: 9, CreatedAt: testNow})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if st.JobByID(high.ID).Status != store.JobAssigned {
		t.Error("high priority job was not assigned first")
	}
	if st.JobByID(low.ID).Status != store.JobPending {
		t.Error("low priority job should still be pending")
	}
}

func TestExplicitDeviceIsUsed(t *testing.T) {
	st := storetest.New()
	wanted, other := phone(st), phone(st)
	h := newFakeHub(other, wanted)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{
		Recipient:         "+33600000000",
		Body:              "hi",
		Mode:              store.ModeQueued,
		RequestedDeviceID: &wanted,
	})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.AssignedDeviceID == nil || *got.AssignedDeviceID != wanted {
		t.Fatalf("assigned to %v, want the requested device %v", got.AssignedDeviceID, wanted)
	}
	if len(h.sentTo(other)) != 0 {
		t.Error("job was pushed to a device the caller did not ask for")
	}
}

// A caller naming a device means a specific SIM or number; substituting another
// would be wrong in a way the caller cannot detect.
func TestExplicitDeviceIsNeverSubstituted(t *testing.T) {
	st := storetest.New()
	absent, available := phone(st), phone(st)
	h := newFakeHub(available)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{
		Recipient:         "+33600000000",
		Body:              "hi",
		Mode:              store.ModeQueued,
		RequestedDeviceID: &absent,
	})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if got := st.JobByID(job.ID); got.Status != store.JobPending {
		t.Errorf("status = %q, want %q (job must wait, not be rerouted)", got.Status, store.JobPending)
	}
	if h.totalSent() != 0 {
		t.Error("job was rerouted to another device")
	}
}

func TestImmediateFailsFastWhenNoDeviceReady(t *testing.T) {
	st := storetest.New()
	h := newFakeHub() // empty fleet
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+1", Body: "otp", Mode: store.ModeImmediate})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed {
		t.Fatalf("status = %q, want %q", got.Status, store.JobFailed)
	}
	if got.ErrorCode != "no_device_available" {
		t.Errorf("error code = %q, want %q", got.ErrorCode, "no_device_available")
	}
}

func TestImmediateFailsFastWhenRequestedDeviceNotReady(t *testing.T) {
	st := storetest.New()
	absent := phone(st)
	h := newFakeHub(phone(st))
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{
		Recipient:         "+1",
		Body:              "otp",
		Mode:              store.ModeImmediate,
		RequestedDeviceID: &absent,
	})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed {
		t.Fatalf("status = %q, want %q", got.Status, store.JobFailed)
	}
	if got.ErrorCode != "device_unavailable" {
		t.Errorf("error code = %q, want %q", got.ErrorCode, "device_unavailable")
	}
}

func TestQueuedWaitsThenSendsWhenADeviceAppears(t *testing.T) {
	st := storetest.New()
	h := newFakeHub() // nobody ready yet
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+1", Body: "bulk", Mode: store.ModeQueued})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("first Tick: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobPending {
		t.Fatalf("status = %q, want %q", got.Status, store.JobPending)
	}

	// A phone comes online.
	dev := phone(st)
	h.mu.Lock()
	h.ready = append(h.ready, hub.DeviceState{DeviceID: dev})
	h.mu.Unlock()

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobAssigned {
		t.Fatalf("status = %q, want %q", got.Status, store.JobAssigned)
	}
}

func TestScheduledJobIsHeldBackUntilDue(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)

	now := testNow
	s := newScheduler(t, st, h, Options{Now: func() time.Time { return now }})

	job := st.SeedJob(&store.Job{
		Recipient:   "+1",
		Body:        "later",
		Mode:        store.ModeQueued,
		ScheduledAt: ptr(testNow.Add(time.Hour)),
	})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick before due: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobPending {
		t.Fatalf("scheduled job was sent early: status = %q", got.Status)
	}

	now = testNow.Add(2 * time.Hour)
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick after due: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobAssigned {
		t.Fatalf("scheduled job was not sent once due: status = %q", got.Status)
	}
}

// Late delivery of a time-sensitive message is worse than none, so expiry beats
// device availability.
func TestExpiredJobIsFailedNotSent(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{
		Recipient: "+1",
		Body:      "stale otp",
		Mode:      store.ModeQueued,
		ExpiresAt: ptr(testNow.Add(-time.Minute)),
	})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed {
		t.Fatalf("status = %q, want %q", got.Status, store.JobFailed)
	}
	if got.ErrorCode != "expired" {
		t.Errorf("error code = %q, want %q", got.ErrorCode, "expired")
	}
	if h.totalSent() != 0 {
		t.Error("an expired job was pushed to a device")
	}
}

func TestJobExceedingMaxAttemptsIsFailed(t *testing.T) {
	st := storetest.New()
	h := newFakeHub(phone(st))
	s := newScheduler(t, st, h, Options{MaxAttempts: 3})

	job := st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued, Attempts: 3})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed {
		t.Fatalf("status = %q, want %q", got.Status, store.JobFailed)
	}
	if got.ErrorCode != "too_many_attempts" {
		t.Errorf("error code = %q, want %q", got.ErrorCode, "too_many_attempts")
	}
}

// A device that went away between the commit and the push must not leave the
// job stuck assigned to a phone that never got it.
func TestJobIsReleasedWhenTheDeviceIsUnreachable(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	h.sendErr[dev] = hub.ErrDeviceBusy
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	got := st.JobByID(job.ID)
	if got.Status != store.JobPending {
		t.Fatalf("status = %q, want %q", got.Status, store.JobPending)
	}
	if got.AssignedDeviceID != nil {
		t.Errorf("assigned device = %v, want nil after release", got.AssignedDeviceID)
	}
	// The attempt still counts: the point of the counter is to bound how often
	// we try, not how often we succeed.
	if got.Attempts != 1 {
		t.Errorf("attempts = %d, want 1", got.Attempts)
	}
}

// Per-device throughput is the binding constraint, so a batch must not all land
// on one phone.
func TestLoadIsSpreadAcrossReadyDevices(t *testing.T) {
	st := storetest.New()
	a, b, c := phone(st), phone(st), phone(st)
	h := newFakeHub(a, b, c)
	s := newScheduler(t, st, h, Options{})

	for range 9 {
		st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})
	}

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	for _, d := range []uuid.UUID{a, b, c} {
		if n := len(h.sentTo(d)); n != 3 {
			t.Errorf("device %v got %d jobs, want 3", d, n)
		}
	}
}

// A phone low on battery is a last resort: the others go first, but alone it
// still sends.
func TestLowBatteryIsUsedLast(t *testing.T) {
	st := storetest.New()
	low, charged := phone(st), phone(st)
	h := newFakeHub(low, charged)
	h.ready[0].LowBattery = true
	s := newScheduler(t, st, h, Options{})
	send := func(n int) {
		t.Helper()
		for range n {
			st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})
		}
		if err := s.Tick(context.Background()); err != nil {
			t.Fatalf("Tick: %v", err)
		}
	}

	send(4)
	if got := len(h.sentTo(charged)); got != 4 {
		t.Errorf("the charged phone got %d jobs, want all 4", got)
	}
	if got := len(h.sentTo(low)); got != 0 {
		t.Errorf("the low phone got %d jobs while another could send", got)
	}

	h.ready = h.ready[:1]
	send(2)
	if got := len(h.sentTo(low)); got != 2 {
		t.Errorf("alone, the low phone got %d jobs, want 2", got)
	}
}

func TestBatchSizeBoundsOneTick(t *testing.T) {
	st := storetest.New()
	h := newFakeHub(phone(st))
	s := newScheduler(t, st, h, Options{BatchSize: 2})

	for range 5 {
		st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})
	}

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := h.totalSent(); got != 2 {
		t.Errorf("sent %d jobs in one tick, want 2", got)
	}
}

func TestTerminalJobsAreNotReconsidered(t *testing.T) {
	st := storetest.New()
	h := newFakeHub(phone(st))
	s := newScheduler(t, st, h, Options{})

	for _, status := range []store.JobStatus{store.JobSent, store.JobDelivered, store.JobFailed, store.JobCancelled, store.JobAssigned} {
		st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued, Status: status})
	}

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := h.totalSent(); got != 0 {
		t.Errorf("sent %d already-resolved jobs, want 0", got)
	}
}

func TestAssignmentIsAudited(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})

	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	events := st.AllEvents()
	if len(events) != 1 {
		t.Fatalf("recorded %d events, want 1", len(events))
	}
	e := events[0]
	if e.JobID != job.ID {
		t.Errorf("event job = %v, want %v", e.JobID, job.ID)
	}
	if e.Status != store.JobAssigned {
		t.Errorf("event status = %q, want %q", e.Status, store.JobAssigned)
	}
	if e.DeviceID == nil || *e.DeviceID != dev {
		t.Errorf("event device = %v, want %v", e.DeviceID, dev)
	}
}

func TestTickPropagatesHubError(t *testing.T) {
	st := storetest.New()
	h := newFakeHub()
	sentinel := errors.New("hub is down")
	h.listErr = sentinel
	s := newScheduler(t, st, h, Options{})

	if err := s.Tick(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("Tick = %v, want %v", err, sentinel)
	}
}

func TestTickPropagatesStoreError(t *testing.T) {
	st := storetest.New()
	h := newFakeHub(phone(st))
	s := newScheduler(t, st, h, Options{})

	sentinel := errors.New("database is down")
	st.FailNext(sentinel)

	if err := s.Tick(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("Tick = %v, want %v", err, sentinel)
	}
}

// A failing tick must not take the loop down: the next pass re-derives
// everything anyway.
func TestRunSurvivesAFailingTick(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{Interval: 5 * time.Millisecond})

	st.FailNext(errors.New("transient"))
	st.SeedJob(&store.Job{Recipient: "+1", Body: "x", Mode: store.ModeQueued})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = s.Run(ctx)
	}()

	deadline := time.After(3 * time.Second)
	for h.totalSent() == 0 {
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatal("scheduler never recovered from a failing tick")
		case <-time.After(5 * time.Millisecond):
		}
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
}

// --- device rules -----------------------------------------------------------

func seedRuled(st *storetest.Store, p policy.Policy, sims ...store.SimInfo) uuid.UUID {
	return st.SeedDevice(&store.Device{Enabled: true, Policy: p, Sims: sims}).ID
}

func TestRulesRouteEachRecipientToADeviceThatAcceptsIt(t *testing.T) {
	st := storetest.New()
	bf := seedRuled(st, policy.Policy{Accept: policy.AcceptRules{Countries: []string{"BF"}}})
	ci := seedRuled(st, policy.Policy{Accept: policy.AcceptRules{Countries: []string{"CI"}}})
	h := newFakeHub(bf, ci)
	s := newScheduler(t, st, h, Options{})

	toBF := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "a", Mode: store.ModeQueued})
	toCI := st.SeedJob(&store.Job{Recipient: "+22501000000", Body: "b", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if got := st.JobByID(toBF.ID).AssignedDeviceID; got == nil || *got != bf {
		t.Errorf("BF job went to %v, want the BF device", got)
	}
	if got := st.JobByID(toCI.ID).AssignedDeviceID; got == nil || *got != ci {
		t.Errorf("CI job went to %v, want the CI device", got)
	}
}

// Waiting cannot change a "no" that does not depend on the time.
func TestRecipientNoDeviceAcceptsFailsAtOnce(t *testing.T) {
	st := storetest.New()
	dev := seedRuled(st, policy.Policy{Accept: policy.AcceptRules{Pattern: `^\+226`}})
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed || got.ErrorCode != "no_device_accepts" {
		t.Errorf("status %q code %q, want failed/no_device_accepts", got.Status, got.ErrorCode)
	}
	if h.totalSent() != 0 {
		t.Error("a job was pushed to a device whose rules refuse it")
	}
}

func TestOutsideHoursQueuedWaitsImmediateFails(t *testing.T) {
	st := storetest.New()
	// Open only 01:00-02:00 UTC; the scheduler's clock says 12:00 UTC.
	closed := policy.Policy{Availability: policy.Availability{
		TimeZone: "UTC",
		Windows:  []policy.Window{{Start: 60, End: 120}},
	}}
	dev := seedRuled(st, closed)
	h := newFakeHub(dev)
	noon := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	s := newScheduler(t, st, h, Options{Now: func() time.Time { return noon }})

	queued := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "q", Mode: store.ModeQueued})
	immediate := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "i", Mode: store.ModeImmediate})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	if got := st.JobByID(queued.ID).Status; got != store.JobPending {
		t.Errorf("queued job status %q, want pending until the window opens", got)
	}
	if got := st.JobByID(immediate.ID); got.Status != store.JobFailed || got.ErrorCode != "no_device_available" {
		t.Errorf("immediate job %q/%q, want failed/no_device_available", got.Status, got.ErrorCode)
	}
	if h.totalSent() != 0 {
		t.Error("a job was pushed outside the device's hours")
	}
}

func TestSIMRulesPickTheSIM(t *testing.T) {
	st := storetest.New()
	dev := seedRuled(st,
		policy.Policy{Sims: []policy.SimPolicy{
			{SubscriptionID: 1, Accept: policy.AcceptRules{Countries: []string{"CI"}}},
		}},
		store.SimInfo{SubscriptionID: 1, SlotIndex: 0, IsDefaultSMS: true},
		store.SimInfo{SubscriptionID: 2, SlotIndex: 1},
	)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "bf", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	msgs := h.sentTo(dev)
	if len(msgs) != 1 {
		t.Fatalf("sent %d, want 1", len(msgs))
	}
	if sub := msgs[0].GetSendSmsJob().GetSubscriptionId(); sub != 2 {
		t.Errorf("sent from SIM %d, want 2 (the default SIM only takes CI)", sub)
	}
}

func TestRequestedDeviceWhoseRulesRefuseFails(t *testing.T) {
	st := storetest.New()
	dev := seedRuled(st, policy.Policy{Accept: policy.AcceptRules{Countries: []string{"CI"}}})
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{
		Recipient: "+22670000000", Body: "x", Mode: store.ModeQueued, RequestedDeviceID: ptr(dev),
	})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed || got.ErrorCode != "rejected_by_device_rules" {
		t.Errorf("status %q code %q, want failed/rejected_by_device_rules", got.Status, got.ErrorCode)
	}
}

// A disabled device's rules do not count: if only it would accept, nobody will.
func TestOnlyEnabledDevicesCountAsAccepting(t *testing.T) {
	st := storetest.New()
	off := st.SeedDevice(&store.Device{Enabled: false}).ID
	_ = seedRuled(st, policy.Policy{Accept: policy.AcceptRules{Countries: []string{"CI"}}})
	h := newFakeHub()
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "x", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := st.JobByID(job.ID); got.ErrorCode != "no_device_accepts" {
		t.Errorf("code %q, want no_device_accepts (the device %v that would accept is disabled)", got.ErrorCode, off)
	}
}

// --- send limits ------------------------------------------------------------

// A device at its hourly cap is skipped for this tick; the job goes to the
// other device, or waits.
func TestHourlyCapStopsHandingOutJobs(t *testing.T) {
	st := storetest.New()
	capped := seedRuled(st, policy.Policy{Limits: policy.Limits{PerHour: 2}})
	h := newFakeHub(capped)
	s := newScheduler(t, st, h, Options{})

	var jobs []*store.Job
	for range 3 {
		jobs = append(jobs, st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "x", Mode: store.ModeQueued}))
	}
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if n := h.totalSent(); n != 2 {
		t.Fatalf("handed out %d jobs within one tick, want the cap of 2", n)
	}
	pending := 0
	for _, j := range jobs {
		if st.JobByID(j.ID).Status == store.JobPending {
			pending++
		}
	}
	if pending != 1 {
		t.Errorf("%d jobs pending, want 1 waiting for the window", pending)
	}

	// The next tick still sees the two in flight, counted from the store.
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if n := h.totalSent(); n != 2 {
		t.Errorf("second tick handed out more: %d total, want 2", n)
	}
}

func TestSIMCapMovesToTheOtherSIMAndIsRecorded(t *testing.T) {
	st := storetest.New()
	dev := seedRuled(st,
		policy.Policy{Sims: []policy.SimPolicy{
			{SubscriptionID: 1, Limits: policy.Limits{PerHour: 1}},
		}},
		store.SimInfo{SubscriptionID: 1, IsDefaultSMS: true},
		store.SimInfo{SubscriptionID: 2},
	)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	a := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "a", Mode: store.ModeQueued, Priority: 2})
	b := st.SeedJob(&store.Job{Recipient: "+22670000001", Body: "b", Mode: store.ModeQueued, Priority: 1})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := st.JobByID(a.ID).AssignedSubscriptionID; got == nil || *got != 1 {
		t.Errorf("first job on SIM %v, want 1 (the default)", got)
	}
	if got := st.JobByID(b.ID).AssignedSubscriptionID; got == nil || *got != 2 {
		t.Errorf("second job on SIM %v, want 2 (SIM 1 at its cap)", got)
	}
}

// A cap is "not now", never "never": the recipient is still accepted.
func TestCappedFleetMakesJobsWaitNotFail(t *testing.T) {
	st := storetest.New()
	dev := seedRuled(st, policy.Policy{Limits: policy.Limits{PerDay: 1}})
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	first := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "a", Mode: store.ModeQueued})
	second := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "b", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	// Which one goes first is not the point (both are created in the same
	// instant on some clocks): one is placed, the other waits, none fails.
	pending := 0
	for _, j := range []*store.Job{first, second} {
		switch got := st.JobByID(j.ID); got.Status {
		case store.JobPending:
			pending++
		case store.JobFailed:
			t.Errorf("a job beyond the cap failed (%s); want it to wait", got.ErrorCode)
		}
	}
	if pending != 1 {
		t.Errorf("%d jobs pending, want 1 waiting beyond the cap", pending)
	}
}

// A device disabled while still connected is listed ready by the hub for a
// moment; it must not be handed work in that moment.
func TestDisabledButConnectedDeviceGetsNoJob(t *testing.T) {
	st := storetest.New()
	off := st.SeedDevice(&store.Device{Enabled: false}).ID
	on := st.SeedDevice(&store.Device{Enabled: true}).ID
	h := newFakeHub(off, on)
	s := newScheduler(t, st, h, Options{})

	for range 3 {
		st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "x", Mode: store.ModeQueued})
	}
	pinned := st.SeedJob(&store.Job{Recipient: "+22670000000", Body: "p", Mode: store.ModeQueued, RequestedDeviceID: ptr(off)})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if n := len(h.sentTo(off)); n != 0 {
		t.Errorf("disabled device was handed %d jobs", n)
	}
	if n := len(h.sentTo(on)); n != 3 {
		t.Errorf("enabled device got %d jobs, want 3", n)
	}
	if got := st.JobByID(pinned.ID).Status; got != store.JobPending {
		t.Errorf("job pinned to the disabled device is %q, want pending until it is re-enabled", got)
	}
}

// --- accounts ---------------------------------------------------------------

// routerFunc adapts a function to Router.
type routerFunc func(account uuid.UUID) []uuid.UUID

func (f routerFunc) Carriers(_ context.Context, account uuid.UUID) ([]uuid.UUID, error) {
	return f(account), nil
}

func TestJobsGoOnlyToTheirAccountsDevices(t *testing.T) {
	st := storetest.New()
	a, b := uuid.New(), uuid.New()
	devA := st.SeedDevice(&store.Device{Enabled: true, AccountID: a}).ID
	devB := st.SeedDevice(&store.Device{Enabled: true, AccountID: b}).ID
	h := newFakeHub(devA, devB)
	s := newScheduler(t, st, h, Options{})

	var jobsA, jobsB []uuid.UUID
	for range 3 {
		jobsA = append(jobsA, st.SeedJob(&store.Job{AccountID: a, Recipient: "+33600000000", Body: "a", Mode: store.ModeQueued}).ID)
		jobsB = append(jobsB, st.SeedJob(&store.Job{AccountID: b, Recipient: "+33600000000", Body: "b", Mode: store.ModeQueued}).ID)
	}
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}

	for want, ids := range map[uuid.UUID][]uuid.UUID{devA: jobsA, devB: jobsB} {
		for _, id := range ids {
			if got := st.JobByID(id).AssignedDeviceID; got == nil || *got != want {
				t.Errorf("job %s went to %v, want its account's device %s", id, got, want)
			}
		}
	}
}

// An account without phones waits; it never borrows another account's.
func TestAnAccountWithoutDevicesWaits(t *testing.T) {
	st := storetest.New()
	dev := phone(st)
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{AccountID: uuid.New(), Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobPending {
		t.Errorf("status = %s, want pending", got.Status)
	}
	if h.totalSent() != 0 {
		t.Errorf("sent %d, want 0", h.totalSent())
	}
}

// A router can lend an account another's devices: a shared pool.
func TestRouterLendsAPool(t *testing.T) {
	st := storetest.New()
	pool, customer := uuid.New(), uuid.New()
	dev := st.SeedDevice(&store.Device{Enabled: true, AccountID: pool}).ID
	h := newFakeHub(dev)
	s := newScheduler(t, st, h, Options{Router: routerFunc(func(acc uuid.UUID) []uuid.UUID {
		if acc == customer {
			return []uuid.UUID{pool}
		}
		return []uuid.UUID{acc}
	})})

	job := st.SeedJob(&store.Job{AccountID: customer, Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := st.JobByID(job.ID).AssignedDeviceID; got == nil || *got != dev {
		t.Errorf("assigned %v, want the pool device", got)
	}
}

func TestRequestingAnotherAccountsDeviceFails(t *testing.T) {
	st := storetest.New()
	other := st.SeedDevice(&store.Device{Enabled: true, AccountID: uuid.New()}).ID
	h := newFakeHub(other)
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued, RequestedDeviceID: &other})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	got := st.JobByID(job.ID)
	if got.Status != store.JobFailed || got.ErrorCode != "device_not_allowed" {
		t.Errorf("status %s / %q, want failed / device_not_allowed", got.Status, got.ErrorCode)
	}
	if h.totalSent() != 0 {
		t.Errorf("sent %d, want 0", h.totalSent())
	}
}

// A device the store no longer knows — deleted while still connected — gets
// no work.
func TestUnknownConnectedDeviceGetsNoJob(t *testing.T) {
	st := storetest.New()
	h := newFakeHub(uuid.New())
	s := newScheduler(t, st, h, Options{})

	job := st.SeedJob(&store.Job{Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued})
	if err := s.Tick(context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if got := st.JobByID(job.ID); got.Status != store.JobPending || h.totalSent() != 0 {
		t.Errorf("status %s, sent %d; want pending, 0", got.Status, h.totalSent())
	}
}
