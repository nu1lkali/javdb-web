package device

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	sdkdevice "github.com/nu1lkali/javdb-web/sdk/device"
)

type memoryStore struct {
	creds sdkdevice.Credentials
	load  int32
	save  int32
}

func (m *memoryStore) Load(context.Context) (sdkdevice.Credentials, error) {
	atomic.AddInt32(&m.load, 1)
	return m.creds, nil
}

func (m *memoryStore) Save(_ context.Context, c sdkdevice.Credentials) error {
	atomic.AddInt32(&m.save, 1)
	m.creds = c
	return nil
}

func TestManagerLoadsStoreOnce(t *testing.T) {
	store := &memoryStore{creds: sdkdevice.Credentials{DeviceID: "stored-id", DeviceSecret: "stored-secret"}}
	m := NewManager(store, sdkdevice.Credentials{})
	var calls int32
	register := func(context.Context) (sdkdevice.Credentials, error) {
		atomic.AddInt32(&calls, 1)
		return sdkdevice.Credentials{}, errors.New("must not register")
	}
	for range 5 {
		creds, err := m.Credentials(context.Background(), register)
		if err != nil {
			t.Fatal(err)
		}
		if creds.DeviceID != "stored-id" || creds.DeviceSecret != "stored-secret" {
			t.Fatalf("creds = %+v", creds)
		}
	}
	if got := atomic.LoadInt32(&store.load); got != 1 {
		t.Fatalf("store loads = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("register calls = %d, want 0", got)
	}
}

func TestManagerRegistersAndSharesConcurrently(t *testing.T) {
	store := &memoryStore{}
	m := NewManager(store, sdkdevice.Credentials{})
	var calls int32
	register := func(context.Context) (sdkdevice.Credentials, error) {
		atomic.AddInt32(&calls, 1)
		return sdkdevice.Credentials{DeviceID: "new-id", DeviceSecret: "new-secret"}, nil
	}
	results := make(chan sdkdevice.Credentials, 8)
	for range 8 {
		go func() {
			creds, err := m.Credentials(context.Background(), register)
			if err != nil {
				results <- sdkdevice.Credentials{}
				return
			}
			results <- creds
		}()
	}
	for range 8 {
		creds := <-results
		if creds.DeviceID != "new-id" || creds.DeviceSecret != "new-secret" {
			t.Fatalf("creds = %+v", creds)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("register calls = %d, want 1", got)
	}
	if got := atomic.LoadInt32(&store.save); got != 1 {
		t.Fatalf("store saves = %d, want 1", got)
	}
}

func TestManagerInvalidateReregisters(t *testing.T) {
	store := &memoryStore{}
	m := NewManager(store, sdkdevice.Credentials{})
	var calls int32
	register := func(context.Context) (sdkdevice.Credentials, error) {
		n := atomic.AddInt32(&calls, 1)
		return sdkdevice.Credentials{DeviceID: "id-" + string(rune('0'+n)), DeviceSecret: "secret"}, nil
	}
	first, err := m.Credentials(context.Background(), register)
	if err != nil {
		t.Fatal(err)
	}
	m.Invalidate(first)
	second, err := m.Credentials(context.Background(), register)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatalf("invalidate did not force re-registration: %+v", first)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("register calls = %d, want 2", got)
	}
}

type failingLoadStore struct {
	saved sdkdevice.Credentials
}

func (s *failingLoadStore) Load(context.Context) (sdkdevice.Credentials, error) {
	return sdkdevice.Credentials{}, errors.New("device credentials: corrupt file")
}

func (s *failingLoadStore) Save(_ context.Context, c sdkdevice.Credentials) error {
	s.saved = c
	return nil
}

func TestManagerFallsBackToRegistrationWhenStoreLoadFails(t *testing.T) {
	store := &failingLoadStore{}
	m := NewManager(store, sdkdevice.Credentials{})
	var calls int32
	register := func(context.Context) (sdkdevice.Credentials, error) {
		atomic.AddInt32(&calls, 1)
		return sdkdevice.Credentials{DeviceID: "fresh-id", DeviceSecret: "fresh-secret"}, nil
	}
	creds, err := m.Credentials(context.Background(), register)
	if err != nil {
		t.Fatalf("Credentials() error = %v, want recovery by registering", err)
	}
	if creds.DeviceID != "fresh-id" || store.saved != creds {
		t.Fatalf("creds = %+v, saved = %+v", creds, store.saved)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("register calls = %d, want 1", got)
	}
}
