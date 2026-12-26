package store

import (
	"bytes"
	"testing"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
)

func TestLANReviewDurability(t *testing.T) {
	for _, mode := range []string{"unsealed", "seal", "grant", "rollback", "expired", "clock", "pause", "remove", "revoke", "stale", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			s, path := openTemp(t)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			pk := key(6)
			id := identity.DeviceID(pk)
			d, err := s.AddDevice(id, pk, "known")
			check(err)
			src, err := s.AddBinding("source", id, "builtin.tailcat", []byte("context"))
			check(err)
			check(s.ApproveDevice(id, d.Revision, map[string]int64{src.ID: src.Revision}))
			d, err = s.Device(id)
			check(err)
			src, err = s.Binding(src.ID)
			check(err)
			if p, _ := s.AutoLANState(id); p != "add" {
				t.Fatal("legacy peer not eligible")
			}
			b, err := s.StageAutomaticLAN("lan", id, pk, d.Revision)
			check(err)

			if _, err := s.StageAutomaticLAN("second", id, pk, d.Revision); err == nil {
				t.Fatal("duplicate prompt")
			}
			k := [32]byte{4}
			until := time.Now().Add(time.Minute)
			if mode == "timeout" {
				until = time.Now().Add(-time.Second)
			}
			if mode == "rollback" {
				_, err = s.db.Exec("CREATE TRIGGER fail_review BEFORE UPDATE ON lan_reviews BEGIN SELECT RAISE(ABORT,'injected'); END")
				check(err)
			}
			if mode != "unsealed" {
				err = s.SaveLANReview(d, b, src, "review", k, mode == "grant" || mode == "rollback" || mode == "timeout", until)
				if mode == "rollback" || mode == "timeout" {
					if err == nil {
						t.Fatal("failed commit succeeded")
					}
				} else {
					check(err)
				}
			}
			switch mode {
			case "expired", "clock":
				delta := ReviewTTL
				if mode == "expired" {
					delta = -delta
				}
				_, err = s.db.Exec("UPDATE lan_reviews SET created=?", time.Now().Add(delta).UnixMilli())
				check(err)
			case "pause":
				_, err = s.SetBindingSync(src.ID, src.Revision, false)
				check(err)
			case "remove":
				check(s.RemoveBinding(src.ID, src.Revision))
			case "revoke":
				check(s.RevokeDevice(id, d.Revision))
			case "stale":
				_, err = s.SetDeviceName(id, d.Revision, "renamed")
				check(err)
			}
			check(s.Close())
			s, err = Open(path)
			check(err)
			defer func() { _ = s.Close() }()
			if _, err = s.ReviewSecret(id, "different", true); err == nil {
				t.Fatal("review replay")
			}
			p, _ := s.AutoLANState(id)
			if mode == "grant" || mode == "seal" {
				want := "answer"
				if mode == "seal" {
					want = "recover"
				}
				if p != want {
					t.Fatalf("state %q want %q", p, want)
				}
				secret, err := s.ReviewSecret(id, "review", mode == "seal")
				check(err)
				if secret != k {
					t.Fatal("original context lost")
				}
				if _, err = s.ReviewSecret(id, "review", true); err == nil {
					t.Fatal("repeated promotion")
				}
				b, err = s.InstanceBinding(id, LANInstance)
				check(err)
				if b.State != BindingAuthorized || b.Revision != 2 {
					t.Fatal("grant not committed once")
				}
				check(s.RemoveBinding(b.ID, b.Revision))
				if p, _ = s.AutoLANState(id); p != "" {
					t.Fatal("removed grant reoffered")
				}
				return
			}
			if _, err = s.ReviewSecret(id, "review", true); err == nil {
				t.Fatal("stale seal promoted")
			}
			if b, err = s.InstanceBinding(id, LANInstance); err == nil && b.State == BindingAuthorized {
				t.Fatal("orphan grant")
			}
			if p != "" {
				t.Fatal("stale state eligible")
			}
		})
	}
}

func TestLANRestore(t *testing.T) {
	for _, cut := range []string{"delete", "reject", "stale", "rollback", "success", "revoke", "timeout", "source"} {
		t.Run(cut, func(t *testing.T) {
			s, path := openTemp(t)
			defer func() { _ = s.Close() }()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			pk := key(8)
			id := identity.DeviceID(pk)
			d, err := s.AddDevice(id, pk, "known")
			check(err)
			src, err := s.AddBinding("source", id, "builtin.tailcat", []byte("tc"))
			check(err)
			check(s.ApproveDevice(id, d.Revision, map[string]int64{src.ID: src.Revision}))
			d, err = s.Device(id)
			check(err)
			src, err = s.Binding(src.ID)
			check(err)
			check(s.RequestLANRestore(id, d.Revision, "no-response"))
			if purpose, _ := s.AutoLANState(id); purpose != "add" {
				t.Fatal("unconfirmed restore suppressed first add")
			}
			old, err := s.StageAutomaticLAN("original", id, pk, d.Revision)
			check(err)
			until := time.Now().Add(time.Minute)
			oldKey, newKey := [32]byte{1}, [32]byte{2}
			check(s.SaveLANReview(d, old, src, "prior", oldKey, true, until))
			old, err = s.Binding(old.ID)
			check(err)
			if s.RequestLANRestore(id, d.Revision, "bad") == nil {
				t.Fatal("retained side initiated")
			}
			if cut == "delete" {
				check(s.RemoveBinding(old.ID, old.Revision))
				if p, _ := s.AutoLANState(id); p != "" {
					t.Fatal("deletion rearmed automatic invitation")
				}
				if _, err = s.StageLANRestore(d, "unsolicited", true, "new", "local-unsolicited"); err == nil {
					t.Fatal("missing explicit intent")
				}
				check(s.RequestLANRestore(id, d.Revision, "first"))
				check(s.RequestLANRestore(id, d.Revision, "second"))
				if _, err = s.StageLANRestore(d, "first", true, "stale", "local-first"); err == nil {
					t.Fatal("replaced intent")
				}
				b, err := s.StageLANRestore(d, "second", true, "new", "local-second")
				check(err)
				if _, err = s.StageLANRestore(d, "second", true, "dup", "local-second"); err == nil {
					t.Fatal("duplicate request")
				}
				check(s.SaveLANReview(d, b, src, "second", newKey, false, until))
				if s.RequestLANRestore(id, d.Revision, "third") == nil {
					t.Fatal("live seal displaced")
				}
				if s.LANGrantCurrent(b, uint64(d.Revision+b.AuthRevision)) {
					t.Fatal("seal grants access")
				}
				check(s.RemoveBinding(b.ID, b.Revision))
				if _, err = s.ReviewSecret(id, "second", true); err == nil {
					t.Fatal("late promotion after revoke")
				}
				return
			}
			b, err := s.StageLANRestore(d, "renew", false, "", "local-renew")
			check(err)
			if _, err = s.StageLANRestore(d, "renew", false, "", "local-renew"); err == nil {
				t.Fatal("duplicate offer")
			}
			if s.SaveLANReview(d, b, src, "other", newKey, true, until) == nil {
				t.Fatal("wrong review")
			}
			if cut == "reject" {
				if s.LANRearmID(id) != "" {
					t.Fatal("presentation counted as refusal")
				}
				check(s.RefuseLAN(id, d.Revision, "local-renew"))
				if s.RemoteLANRefused(id) {
					t.Fatal("remote erased local refusal")
				}
				check(s.Close())
				s, err = Open(path)
				check(err)
				if s.LANRearmID(id) != "local-renew" {
					t.Fatal("lost refusal fence")
				}
				if _, err = s.StageLANRestore(d, "retry", false, "", "local-retry"); err == nil {
					t.Fatal("nag after restart")
				}
				check(s.RearmLAN(id, d.Revision, "local-renew"))
				if _, err = s.StageLANRestore(d, "renew", false, "", "local-renew"); err == nil {
					t.Fatal("old offer replay")
				}
				if s.SaveLANReview(d, b, src, "renew", newKey, true, until) == nil {
					t.Fatal("late final")
				}
				_, err = s.StageLANRestore(d, "fresh", false, "", "local-fresh")
				check(err)
				if s.RearmLAN(id, d.Revision, "local-renew") == nil {
					t.Fatal("stale rearm")
				}
			} else {
				switch cut {
				case "rollback":
					_, err = s.db.Exec(`CREATE TRIGGER fail_replace BEFORE UPDATE ON lan_reviews WHEN NEW.review='renew' BEGIN SELECT RAISE(ABORT,'injected'); END`)
					check(err)
				case "stale":
					old, err = s.SetBindingSync(b.ID, b.Revision, false)
					check(err)
				case "source":
					check(s.RemoveBinding(src.ID, src.Revision))
				case "revoke":
					check(s.RemoveBinding(b.ID, b.Revision))
				case "timeout":
					until = time.Now().Add(-time.Minute)
				}
				err = s.SaveLANReview(d, b, src, "renew", newKey, true, until)
				if cut == "success" {
					check(err)
					check(s.Close())
					s, err = Open(path)
					check(err)
					k, err := s.ReviewSecret(id, "renew", false)
					check(err)
					current, err := s.Binding(b.ID)
					check(err)
					if k != newKey || current.AuthRevision != old.AuthRevision+1 || current.Policy != old.Policy || s.LANRearmID(id) != "" {
						t.Fatal("bad replacement")
					}
					if _, err = s.ReviewSecret(id, "prior", false); err == nil {
						t.Fatal("old receipt live")
					}
					if s.SaveLANReview(d, b, src, "renew", newKey, true, until) == nil {
						t.Fatal("repeat final")
					}
					return
				}
				if err == nil {
					t.Fatal("stale commit")
				}
				if cut == "revoke" {
					if _, err = s.Binding(b.ID); err == nil {
						t.Fatal("resurrection")
					}
					return
				}
			}
			kept, err := s.Binding(old.ID)
			check(err)
			if kept.SyncEnabled != old.SyncEnabled || kept.AuthRevision != old.AuthRevision || !bytes.Equal(kept.RemoteContext, oldKey[:]) {
				t.Fatal("changed old grant")
			}
			if cut == "reject" || cut == "rollback" || cut == "timeout" {
				k, err := s.ReviewSecret(id, "prior", false)
				check(err)
				if k != oldKey {
					t.Fatal("lost old proof")
				}
			}
		})
	}
}

func BenchmarkRestoreStatus(b *testing.B) {
	s, err := Open(b.TempDir() + "/status.sqlite")
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err = s.db.Exec(`INSERT INTO lan_reviews(peer) VALUES('missing')`); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s.RestoreStatus("missing") != "scan" {
			b.Fatal("missing scan")
		}
	}
}
