package privateinbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/internal/store"
)

func TestPublicationDuringScan(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(t.TempDir(), "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	var scan func() error
	b := Open(With(t.Context(), dir, "private:", &scan), db)
	b.BeginReceive()
	b.BeginReceive()
	name := filepath.Join(dir, "publishing")
	if err := os.WriteFile(name, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := scan(); err != nil {
		t.Fatal(err)
	}
	b.EndReceive(true)
	b.Retry()
	if _, err := os.Stat(name); err != nil {
		t.Fatal("removed a file before adoption")
	}
	if !b.Hold("private:publishing") || b.Hold("private:.") || b.Hold("private:../fixture") || b.Hold("external:publishing") {
		t.Fatal("incorrect ownership scope")
	}
	b.EndReceive(false)
	if _, err := os.Stat(name); err != nil {
		t.Fatal("removed an active import")
	}
	b.Release("private:publishing")
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("did not reclaim an uncommitted import")
	}
	b.Close()
	if err := scan(); err == nil {
		t.Fatal("scanned after profile close")
	}
}
