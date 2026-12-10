package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// jobStore returns a store on a controllable clock so lease expiry and retry
// backoff can be tested without sleeping.
func jobStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	st := testStore(t)
	clock := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	st.nowFn = func() time.Time { return clock }
	return st, &clock
}

func jobByID(t *testing.T, st *Store, id string) Job {
	t.Helper()
	var j Job
	err := st.DB.QueryRowContext(context.Background(), `SELECT id, kind, subject_id, status, run_at, attempts, lease_until, last_error, created_at FROM jobs WHERE id = ?`, id).
		Scan(&j.ID, &j.Kind, &j.SubjectID, &j.Status, &j.RunAt, &j.Attempts, &j.LeaseUntil, &j.LastError, &j.CreatedAt)
	if err != nil {
		t.Fatalf("read job %s: %v", id, err)
	}
	return j
}

func TestJobClaimFinishLifecycle(t *testing.T) {
	ctx := context.Background()
	st, clock := jobStore(t)
	t0 := *clock

	job, err := st.EnqueueJob(ctx, "discover", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasDueJob(ctx, "discover", "") {
		t.Fatal("fresh job must be due")
	}

	claimed, ok, err := st.ClaimJob(ctx, "discover")
	if err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if claimed.ID != job.ID || claimed.Status != "running" || claimed.Attempts != 1 {
		t.Fatalf("claimed job: %+v", claimed)
	}
	if got := ParseStamp(claimed.LeaseUntil); !got.Equal(t0.Add(JobLease)) {
		t.Fatalf("lease = %s, want %s", got, t0.Add(JobLease))
	}
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || ok {
		t.Fatalf("second claim must not succeed while lease valid: ok=%v err=%v", ok, err)
	}

	if err := st.FinishJob(ctx, job.ID, nil); err != nil {
		t.Fatal(err)
	}
	row := jobByID(t, st, job.ID)
	if row.Status != "done" || row.Attempts != 1 || row.LeaseUntil != "" {
		t.Fatalf("finished job: %+v", row)
	}
	if st.HasDueJob(ctx, "discover", "") || st.HasActiveJob(ctx, "discover", "") {
		t.Fatal("done job must not be due or active")
	}
	if n := st.PendingJobs(ctx); n != 0 {
		t.Fatalf("pending jobs = %d, want 0", n)
	}
	// A finished job frees the (kind, subject) slot for a new one.
	if _, err := st.EnqueueJob(ctx, "discover", "", t0); err != nil {
		t.Fatalf("enqueue after done: %v", err)
	}
}

func TestJobClaimKindAndFutureRunAt(t *testing.T) {
	ctx := context.Background()
	st, clock := jobStore(t)
	t0 := *clock

	other, err := st.EnqueueJob(ctx, "other", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	future, err := st.EnqueueJob(ctx, "discover", "", t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	if st.HasDueJob(ctx, "discover", "") {
		t.Fatal("future job must not be due")
	}
	if !st.HasActiveJob(ctx, "discover", "") {
		t.Fatal("future job is still active")
	}
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || ok {
		t.Fatalf("future discover must not claim: ok=%v err=%v", ok, err)
	}
	claimed, ok, err := st.ClaimJob(ctx, "other")
	if err != nil || !ok || claimed.ID != other.ID {
		t.Fatalf("claim other kind: %+v ok=%v err=%v", claimed, ok, err)
	}
	if row := jobByID(t, st, future.ID); row.Status != "pending" || row.Attempts != 0 {
		t.Fatalf("future job disturbed by other-kind claim: %+v", row)
	}

	*clock = t0.Add(2 * time.Hour)
	claimed, ok, err = st.ClaimJob(ctx, "discover")
	if err != nil || !ok || claimed.ID != future.ID {
		t.Fatalf("claim at run_at: %+v ok=%v err=%v", claimed, ok, err)
	}
}

func TestJobFinishErrorBackoffAndDead(t *testing.T) {
	ctx := context.Background()
	st, clock := jobStore(t)
	t0 := *clock

	job, err := st.EnqueueJob(ctx, "discover", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")

	// Attempt 1 fails: pending again, due after 1m backoff.
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || !ok {
		t.Fatalf("claim 1: ok=%v err=%v", ok, err)
	}
	if err := st.FinishJob(ctx, job.ID, boom); err != nil {
		t.Fatal(err)
	}
	row := jobByID(t, st, job.ID)
	if row.Status != "pending" || row.Attempts != 1 || row.LastError != "boom" || row.LeaseUntil != "" {
		t.Fatalf("after failure 1: %+v", row)
	}
	if got := ParseStamp(row.RunAt); !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("backoff 1 run_at = %s, want %s", got, t0.Add(time.Minute))
	}
	if _, ok, _ := st.ClaimJob(ctx, "discover"); ok {
		t.Fatal("job must not be claimable during backoff")
	}

	// Attempt 2 fails: 4m backoff.
	*clock = t0.Add(time.Minute)
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || !ok {
		t.Fatalf("claim 2: ok=%v err=%v", ok, err)
	}
	if err := st.FinishJob(ctx, job.ID, boom); err != nil {
		t.Fatal(err)
	}
	row = jobByID(t, st, job.ID)
	if got, want := ParseStamp(row.RunAt), t0.Add(5*time.Minute); !got.Equal(want) {
		t.Fatalf("backoff 2 run_at = %s, want %s", got, want)
	}

	// Attempt 3 fails: dead-lettered.
	*clock = t0.Add(5 * time.Minute)
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || !ok {
		t.Fatalf("claim 3: ok=%v err=%v", ok, err)
	}
	if err := st.FinishJob(ctx, job.ID, boom); err != nil {
		t.Fatal(err)
	}
	row = jobByID(t, st, job.ID)
	if row.Status != "dead" || row.Attempts != 3 {
		t.Fatalf("after failure 3: %+v", row)
	}
	if _, ok, _ := st.ClaimJob(ctx, "discover"); ok {
		t.Fatal("dead job must never claim again")
	}
	if _, err := st.EnqueueJob(ctx, "discover", "", *clock); err != nil {
		t.Fatalf("enqueue after dead: %v", err)
	}
}

func TestJobLeaseExpiryReclaimAndDeadLetter(t *testing.T) {
	ctx := context.Background()
	st, clock := jobStore(t)
	t0 := *clock

	job, err := st.EnqueueJob(ctx, "discover", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || !ok {
		t.Fatalf("claim 1: ok=%v err=%v", ok, err)
	}

	// Each reclaim after the lease lapses counts as a new attempt:
	// crash, crash, crash — the third loss dead-letters instead of reclaiming.
	for wantAttempts := 2; wantAttempts <= MaxJobAttempts; wantAttempts++ {
		*clock = clock.Add(JobLease + time.Minute) // lease lapsed, owner never finished
		claimed, ok, err := st.ClaimJob(ctx, "discover")
		if err != nil || !ok {
			t.Fatalf("reclaim %d: ok=%v err=%v", wantAttempts, ok, err)
		}
		if claimed.ID != job.ID || claimed.Attempts != wantAttempts || claimed.Status != "running" {
			t.Fatalf("reclaim %d: %+v", wantAttempts, claimed)
		}
	}
	*clock = clock.Add(JobLease + time.Minute)
	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || ok {
		t.Fatalf("claim after final lease loss must be empty: ok=%v err=%v", ok, err)
	}
	row := jobByID(t, st, job.ID)
	if row.Status != "dead" || !strings.Contains(row.LastError, "lease expired") {
		t.Fatalf("crash-looped job: %+v", row)
	}
	if st.HasActiveJob(ctx, "discover", "") {
		t.Fatal("dead-lettered job must not be active")
	}
}

func TestFinishJobGuards(t *testing.T) {
	ctx := context.Background()
	st, clock := jobStore(t)

	job, err := st.EnqueueJob(ctx, "discover", "", *clock)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishJob(ctx, job.ID, nil); !errors.Is(err, ErrJobNotRunning) {
		t.Fatalf("finish pending job: err=%v, want ErrJobNotRunning", err)
	}
	if row := jobByID(t, st, job.ID); row.Status != "pending" {
		t.Fatalf("pending job rewritten by bogus finish: %+v", row)
	}
	if err := st.FinishJob(ctx, "j_missing", nil); !errors.Is(err, ErrJobNotFound) {
		t.Fatalf("finish missing job: err=%v, want ErrJobNotFound", err)
	}

	if _, ok, err := st.ClaimJob(ctx, "discover"); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := st.FinishJob(ctx, job.ID, nil); err != nil {
		t.Fatal(err)
	}
	// A late failure must not resurrect a done job into pending/dead.
	if err := st.FinishJob(ctx, job.ID, errors.New("late")); !errors.Is(err, ErrJobNotRunning) {
		t.Fatalf("finish done job: err=%v, want ErrJobNotRunning", err)
	}
	if row := jobByID(t, st, job.ID); row.Status != "done" {
		t.Fatalf("done job rewritten by late finish: %+v", row)
	}
}
