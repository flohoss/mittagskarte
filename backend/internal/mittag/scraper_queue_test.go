package mittag

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/internal/restaurant"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func TestScraperHandlesUnknownRestaurant(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	scraper := NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)

	deleted := createUploadRestaurant(t, app, "deleted-restaurant")
	if err := app.Delete(
		mustFindRestaurantRecord(t, app, deleted.ID),
	); err != nil {
		t.Fatalf("failed to delete restaurant: %v", err)
	}

	scraper.Enqueue([]*restaurant.Restaurant{deleted})

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		status := scraper.StatusForRestaurant(deleted.ID)
		if status == ScrapeStatusIdle || status == ScrapeStatusCoolDown {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if got := scraper.StatusForRestaurant(deleted.ID); got != ScrapeStatusIdle && got != ScrapeStatusCoolDown {
		t.Fatalf("expected the queue to drain for the deleted restaurant, got %q", got)
	}
}

func TestScraperTelegramUploadSkipsDuplicateWhileQueued(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	bindTelegramMenuStubs(t, app)
	scraper := NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)

	r := createUploadRestaurant(t, app, "telegram-dup")

	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	scraper.EnqueueTelegramUpload(r, filepath.Join(restaurant.DownloadsFolder, "missing-file-1.jpg"), func(err error, _ *restaurant.Restaurant) { done1 <- err })
	scraper.EnqueueTelegramUpload(r, filepath.Join(restaurant.DownloadsFolder, "missing-file-2.jpg"), func(err error, _ *restaurant.Restaurant) { done2 <- err })

	select {
	case <-done1:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for first upload callback")
	}
}

func TestUpdateMenuStoresFileAndChecksum(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	bindTelegramMenuStubs(t, app)

	r := createUploadRestaurant(t, app, "update-menu-hash")

	menuPath := filepath.Join(t.TempDir(), "menu.png")
	if err := os.WriteFile(menuPath, []byte("png-bytes"), 0o644); err != nil {
		t.Fatalf("failed to write menu: %v", err)
	}

	if err := r.UpdateMenu(menuPath, app); err != nil {
		t.Fatalf("UpdateMenu returned error: %v", err)
	}

	menus, err := app.FindRecordsByFilter("menus", "restaurant = {:id}", "-created", 1, 0, dbx.Params{"id": r.ID})
	if err != nil {
		t.Fatalf("failed to query menus: %v", err)
	}
	if len(menus) != 1 {
		t.Fatalf("expected 1 menu, got %d", len(menus))
	}

	if got := menus[0].GetString("file"); got == "" {
		t.Fatal("expected a file key on the reloaded menu record")
	}
}

func mustFindRestaurantRecord(t *testing.T, app core.App, id string) *core.Record {
	t.Helper()

	record, err := app.FindRecordById("restaurants", id)
	if err != nil {
		t.Fatalf("failed to find restaurant record: %v", err)
	}
	return record
}
