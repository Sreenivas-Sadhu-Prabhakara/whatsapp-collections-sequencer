package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/whatsapp-collections-sequencer/internal/dunning"
)

func tempStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "book.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	return store, path
}

func TestNewBookStartsUsableAndWritesNothing(t *testing.T) {
	store, path := tempStore(t)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("opening a store created the file before anything was saved: %v", err)
	}
	store.Read(func(b *dunning.Book) {
		if len(b.Ladder) == 0 {
			t.Error("a new book has no ladder")
		}
		if b.Settings.MinGapDays == 0 {
			t.Error("a new book did not take the default settings")
		}
	})
}

func TestWriteIsSavedAndReadBack(t *testing.T) {
	store, path := tempStore(t)
	if err := store.Write(func(b *dunning.Book) error {
		_, err := b.PutCustomer(dunning.Customer{Name: "Sample Traders", Mobile: "9876543210"})
		return err
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the data file was not written: %v", err)
	}
	// The book holds customers' numbers and what they owe.
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("data file mode is %04o, want 0600", mode)
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	reopened.Read(func(b *dunning.Book) {
		if len(b.Customers) != 1 || b.Customers[0].Name != "Sample Traders" {
			t.Fatalf("after reopening: %+v", b.Customers)
		}
		if b.Customers[0].Mobile != "919876543210" {
			t.Errorf("mobile came back as %q", b.Customers[0].Mobile)
		}
	})
}

// A refused edit must leave nothing behind. An import adds several rows before
// one fails, so a half-applied write would put customers on the book that the
// owner was told had not been added.
func TestRefusedWriteChangesNothing(t *testing.T) {
	store, path := tempStore(t)
	if err := store.Write(func(b *dunning.Book) error {
		_, err := b.PutCustomer(dunning.Customer{Name: "Kept"})
		return err
	}); err != nil {
		t.Fatalf("first write: %v", err)
	}

	boom := errors.New("refused")
	err := store.Write(func(b *dunning.Book) error {
		if _, err := b.PutCustomer(dunning.Customer{Name: "Should Not Survive"}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Write returned %v, want the refusal", err)
	}

	store.Read(func(b *dunning.Book) {
		if len(b.Customers) != 1 || b.Customers[0].Name != "Kept" {
			t.Errorf("in memory after a refused write: %+v", b.Customers)
		}
	})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var onDisk dunning.Book
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("the saved file is not valid JSON: %v", err)
	}
	if len(onDisk.Customers) != 1 || onDisk.Customers[0].Name != "Kept" {
		t.Errorf("on disk after a refused write: %+v", onDisk.Customers)
	}
}

func TestHandEditedFileIsRepairedOrRefused(t *testing.T) {
	dir := t.TempDir()

	// Settings left out keep their defaults; a short ladder in the file is not
	// merged into the default one.
	short := filepath.Join(dir, "short.json")
	body := `{"ladder":[{"key":"only","name":"Only","tone":"firm","offsetDays":5,` +
		`"whatsapp":"{amount} on {invoice}","sms":"{amount} on {invoice}"}]}`
	if err := os.WriteFile(short, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(short)
	if err != nil {
		t.Fatalf("OpenStore on a hand-edited file: %v", err)
	}
	store.Read(func(b *dunning.Book) {
		if len(b.Ladder) != 1 {
			t.Errorf("ladder has %d steps, want the one in the file", len(b.Ladder))
		}
		if b.Settings.PromiseGraceDays != dunning.DefaultSettings().PromiseGraceDays {
			t.Error("a setting left out of the file did not take its default")
		}
		if b.Customers == nil || b.Invoices == nil {
			t.Error("lists left out of the file came back nil")
		}
	})

	// A file that is not a book, and a book whose ladder breaks the rules, are
	// both refused rather than silently repaired.
	for name, content := range map[string]string{
		"garbage.json":    `not json at all`,
		"declimb.json":    `{"ladder":[{"key":"a","name":"A","tone":"final","offsetDays":1,"whatsapp":"x","sms":"x"},{"key":"b","name":"B","tone":"polite","offsetDays":2,"whatsapp":"x","sms":"x"}]}`,
		"baddate.json":    `{"invoices":[{"id":"i1","dueOn":"31-31-2026"}]}`,
		"badsetting.json": `{"settings":{"minGapDays":400}}`,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
