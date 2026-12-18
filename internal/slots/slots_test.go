package slots_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/tillit/internal/slots"
)

func TestAcquireHonorsLimitAndReleasesSlot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	first, err := slots.Acquire(t.Context(), 2)
	require.NoError(t, err)
	second, err := slots.Acquire(t.Context(), 2)
	require.NoError(t, err)
	t.Cleanup(first.Release)
	t.Cleanup(second.Release)

	acquired := make(chan *slots.Lease, 1)
	failed := make(chan error, 1)
	go func() {
		lease, err := slots.Acquire(t.Context(), 2)
		if err != nil {
			failed <- err
			return
		}
		acquired <- lease
	}()

	select {
	case lease := <-acquired:
		lease.Release()
		require.FailNow(t, "acquired a third lease with only two slots")
	case err := <-failed:
		require.NoError(t, err)
	case <-time.After(200 * time.Millisecond):
	}

	first.Release()
	select {
	case lease := <-acquired:
		lease.Release()
	case err := <-failed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "waiting acquisition did not receive the released slot")
	}
}

func TestAcquireStopsWaitingWhenContextIsCanceled(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	held, err := slots.Acquire(t.Context(), 1)
	require.NoError(t, err)
	t.Cleanup(held.Release)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = slots.Acquire(ctx, 1)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
