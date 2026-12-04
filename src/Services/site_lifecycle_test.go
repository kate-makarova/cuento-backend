package Services

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSiteStop_CancelsJobsAndWaits(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	var finished atomic.Int32
	for i := 0; i < 3; i++ {
		site.Go(func(ctx context.Context) {
			<-ctx.Done()
			finished.Add(1)
		})
	}
	if err := site.Stop(time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := finished.Load(); got != 3 {
		t.Errorf("%d jobs finished before Stop returned, want 3", got)
	}
}

func TestSiteStop_TimesOutOnJobIgnoringCancel(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	release := make(chan struct{})
	defer close(release)
	site.Go(func(context.Context) { <-release })
	if err := site.Stop(20 * time.Millisecond); !errors.Is(err, ErrStopTimeout) {
		t.Errorf("Stop = %v, want ErrStopTimeout", err)
	}
}

func TestSiteGo_AfterStopStartsNothing(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	if err := site.Stop(time.Second); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	var ran atomic.Bool
	site.Go(func(context.Context) { ran.Store(true) })
	if err := site.Stop(time.Second); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if ran.Load() {
		t.Error("a job started after Stop ran")
	}
}

func TestSiteStart_StopEndsHub(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{})
	site.Start()
	if err := site.Stop(time.Second); err != nil {
		t.Errorf("Stop with a running hub: %v", err)
	}
}

func TestSetSuperuserID(t *testing.T) {
	t.Parallel()
	site := NewSite(SiteConfig{SuperuserID: 2})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // concurrent readers, as requests are; run with -race
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			site.IsSuperuserID(2)
		}
	}()
	site.SetSuperuserID(7)
	wg.Wait()
	if site.IsSuperuserID(2) || !site.IsSuperuserID(7) || site.SuperuserID() != 7 {
		t.Errorf("after SetSuperuserID(7): SuperuserID = %d", site.SuperuserID())
	}
	site.SetSuperuserID(0)
	if site.IsSuperuserID(0) {
		t.Error("user 0 is superuser after SetSuperuserID(0)")
	}
}

func TestRunEvery(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var runs atomic.Int32
	done := make(chan struct{})
	go func() {
		runEvery(ctx, 5*time.Millisecond, func() {
			if runs.Add(1) == 3 {
				cancel()
			}
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runEvery did not return after cancel")
	}
	if got := runs.Load(); got != 3 {
		t.Errorf("fn ran %d times, want 3", got)
	}
}

func TestSleepCtx(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		cancel bool
		d      time.Duration
		want   bool
	}{
		{"elapses", false, time.Millisecond, true},
		{"cancelled first", true, time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancel {
				cancel()
			}
			if got := sleepCtx(ctx, tt.d); got != tt.want {
				t.Errorf("sleepCtx = %v, want %v", got, tt.want)
			}
		})
	}
}
