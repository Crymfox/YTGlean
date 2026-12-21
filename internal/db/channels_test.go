package db

import (
	"context"
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestAddChannelCreatesTracked(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.AddChannel(ctx, "UCtest123", "Test", "url"); err != nil {
		t.Fatalf("AddChannel: %v", err)
	}

	ch, err := store.GetChannelByID(ctx, "UCtest123")
	if err != nil || ch == nil {
		t.Fatalf("GetChannelByID: %v, %v", ch, err)
	}
	if !ch.Tracked {
		t.Fatal("AddChannel should create a tracked channel")
	}
}

func TestEnsureChannelCreatesUntracked(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.EnsureChannel(ctx, "UCtest123", "Test", "url"); err != nil {
		t.Fatalf("EnsureChannel: %v", err)
	}

	ch, _ := store.GetChannelByID(ctx, "UCtest123")
	if ch == nil {
		t.Fatal("channel row not created")
	}
	if ch.Tracked {
		t.Fatal("EnsureChannel should create an untracked channel")
	}
}

func TestEnsureChannelDoesNotDowngradeTracked(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.AddChannel(ctx, "UCtest123", "Original", "url"); err != nil {
		t.Fatalf("AddChannel: %v", err)
	}
	if err := store.EnsureChannel(ctx, "UCtest123", "Other Name", "other-url"); err != nil {
		t.Fatalf("EnsureChannel: %v", err)
	}

	ch, _ := store.GetChannelByID(ctx, "UCtest123")
	if !ch.Tracked {
		t.Fatal("EnsureChannel must not downgrade a tracked channel")
	}
	if ch.Name != "Original" {
		t.Fatalf("name = %q, want %q (tracked channel name must not be overwritten)", ch.Name, "Original")
	}
}

func TestEnsureChannelUpdatesUntrackedMetadata(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	// First ensure with no name (metadata resolution failed to get one)
	if err := store.EnsureChannel(ctx, "UCtest123", "", ""); err != nil {
		t.Fatalf("EnsureChannel: %v", err)
	}
	// Second ensure fills in the name
	if err := store.EnsureChannel(ctx, "UCtest123", "Real Name", "url"); err != nil {
		t.Fatalf("EnsureChannel: %v", err)
	}

	ch, _ := store.GetChannelByID(ctx, "UCtest123")
	if ch.Tracked {
		t.Fatal("channel should still be untracked")
	}
	if ch.Name != "Real Name" {
		t.Fatalf("name = %q, want %q", ch.Name, "Real Name")
	}
}

func TestAddChannelAdoptsUntracked(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	if err := store.EnsureChannel(ctx, "UCtest123", "Auto Name", "url"); err != nil {
		t.Fatalf("EnsureChannel: %v", err)
	}
	if err := store.AddChannel(ctx, "UCtest123", "User Name", "url2"); err != nil {
		t.Fatalf("AddChannel: %v", err)
	}

	ch, _ := store.GetChannelByID(ctx, "UCtest123")
	if !ch.Tracked {
		t.Fatal("AddChannel should adopt the untracked channel (tracked=1)")
	}
	if ch.Name != "User Name" {
		t.Fatalf("name = %q, want %q", ch.Name, "User Name")
	}
}

func TestListTrackedChannelsFilters(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	_ = store.AddChannel(ctx, "UCtracked", "Tracked", "url")
	_ = store.EnsureChannel(ctx, "UCuntracked", "Untracked", "url")

	tracked, err := store.ListTrackedChannels(ctx)
	if err != nil {
		t.Fatalf("ListTrackedChannels: %v", err)
	}
	if len(tracked) != 1 || tracked[0].ChannelID != "UCtracked" {
		t.Fatalf("ListTrackedChannels = %+v, want only UCtracked", tracked)
	}

	all, err := store.ListChannels(ctx)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("ListChannels returned %d, want 2", len(all))
	}
}
