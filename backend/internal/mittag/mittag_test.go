package mittag

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flohoss/mittagskarte/internal/restaurant"
	"github.com/flohoss/mittagskarte/internal/snapotter"
	"github.com/flohoss/mittagskarte/pkg/pdfinfo"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"

	_ "github.com/flohoss/mittagskarte/migrations"
)

func newTestApp(t *testing.T) *tests.TestApp {
	t.Helper()

	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatalf("failed to create test app: %v", err)
	}
	t.Cleanup(app.Cleanup)
	return app
}

func TestMenuRetentionLimit(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	m := &Mittag{app: app}

	limit, err := m.menuRetentionLimit()
	if err != nil {
		t.Fatalf("menuRetentionLimit returned error: %v", err)
	}
	if limit != 10 {
		t.Fatalf("expected retention limit 10 from migrations (MaxSelect), got %d", limit)
	}
}

func TestMenuRetentionLimitSingleSelect(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)

	collection, err := app.FindCachedCollectionByNameOrId("restaurants")
	if err != nil {
		t.Fatalf("failed to find restaurants collection: %v", err)
	}
	menusField := collection.Fields.GetByName("menus").(*core.RelationField)
	originalMaxSelect := menusField.MaxSelect
	menusField.MaxSelect = 1
	if err := app.Save(collection); err != nil {
		t.Fatalf("failed to save collection: %v", err)
	}

	m := &Mittag{app: app}
	limit, err := m.menuRetentionLimit()
	if err != nil {
		t.Fatalf("menuRetentionLimit returned error: %v", err)
	}
	if limit != 1 {
		t.Fatalf("expected retention limit 1 for single-select relation, got %d", limit)
	}

	menusField.MaxSelect = originalMaxSelect
	if err := app.Save(collection); err != nil {
		t.Fatalf("failed to restore collection: %v", err)
	}
}

func TestMenuRetentionLimitNonRelation(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	m := &Mittag{app: app}

	collection, err := app.FindCachedCollectionByNameOrId("restaurants")
	if err != nil {
		t.Fatalf("failed to find restaurants collection: %v", err)
	}
	collection.Fields.RemoveByName("menus")
	collection.Fields.Add(&core.TextField{Name: "menus"})
	if err := app.SaveNoValidate(collection); err != nil {
		t.Fatalf("failed to replace field: %v", err)
	}

	if _, err := m.menuRetentionLimit(); err == nil {
		t.Fatal("expected error when menus is not a relation field, got nil")
	}
}

func TestPdfMetadataIdentifiesContent(t *testing.T) {
	t.Parallel()

	untimestamped := pdfinfo.Metadata{
		Title:        "Da Mamma - Mittagstisch",
		Author:       "Da Mamma eGbR",
		Producer:     "Da Mamma Kartenredaktion",
		PageCount:    1,
		PageWidthPt:  595,
		PageHeightPt: 842,
	}

	tests := []struct {
		name   string
		stored any
		cur    pdfinfo.Metadata
		want   bool
	}{
		{
			name:   "identical metadata without timestamps is not proof of unchanged content",
			stored: untimestamped,
			cur:    untimestamped,
			want:   false,
		},
		{
			name:   "identical metadata with timestamps identifies content",
			stored: pdfinfo.Metadata{Title: "Wochenkarte", ModDate: "D:20260101"},
			cur:    pdfinfo.Metadata{Title: "Wochenkarte", ModDate: "D:20260101"},
			want:   true,
		},
		{
			name:   "timestamped metadata that differs does not identify content",
			stored: pdfinfo.Metadata{Title: "Wochenkarte", ModDate: "D:20260101"},
			cur:    pdfinfo.Metadata{Title: "Wochenkarte", ModDate: "D:20260102"},
			want:   false,
		},
		{
			name:   "missing stored metadata does not identify content",
			stored: nil,
			cur:    pdfinfo.Metadata{Title: "Wochenkarte", ModDate: "D:20260101"},
			want:   false,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := pdfMetadataIdentifiesContent(tc.stored, tc.cur); got != tc.want {
				t.Fatalf("unexpected result, got %v want %v", got, tc.want)
			}
		})
	}
}

func dimensionsMenu(t *testing.T, dimensions string) *core.Record {
	t.Helper()

	app := newTestApp(t)
	collection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	menu := core.NewRecord(collection)
	menu.Set("dimensions", dimensions)
	return menu
}

func createUploadRestaurantFor(t *testing.T, app core.App, slug string) *restaurant.Restaurant {
	t.Helper()

	collection, err := app.FindCachedCollectionByNameOrId("restaurants")
	if err != nil {
		t.Fatalf("failed to find restaurants collection: %v", err)
	}

	record := core.NewRecord(collection)
	record.Set("name", "Gasthaus "+slug)
	record.Set("slug", slug)
	record.Set("method", restaurant.MethodUpload)
	record.Set("latitude", 48.5)
	record.Set("longitude", 9.1)
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to save restaurant record: %v", err)
	}
	return restaurant.New(record)
}

func newMenuRecord(t *testing.T, app core.App, dimensions string) *core.Record {
	t.Helper()

	collection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	menu := core.NewRecord(collection)
	menu.Set("dimensions", dimensions)
	return menu
}

func runAfterCreateHook(t *testing.T, m *Mittag, record *core.Record) {
	t.Helper()

	event := &core.RecordEvent{Record: record}
	if err := m.onMenuAfterCreateSuccess(event); err != nil {
		t.Fatalf("onMenuAfterCreateSuccess returned error: %v", err)
	}
}
func saveMenuRecord(t *testing.T, app core.App, restaurantID, name string) *core.Record {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("menu-bytes-"+name), 0o644); err != nil {
		t.Fatalf("failed to write menu file: %v", err)
	}
	file, err := filesystem.NewFileFromPath(path)
	if err != nil {
		t.Fatalf("failed to build menu file: %v", err)
	}

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}

	record := core.NewRecord(menusCollection)
	record.Set("file", file)
	record.Set("restaurant", restaurantID)
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to save menu record: %v", err)
	}
	return record
}

func dbxParams(id string) (params map[string]any) {
	return map[string]any{"id": id}
}

func TestPeekOrientation(t *testing.T) {
	t.Parallel()

	newMenu := func(dimensions string) *core.Record {
		app := newTestApp(t)
		collection, err := app.FindCachedCollectionByNameOrId("menus")
		if err != nil {
			t.Fatalf("failed to find menus collection: %v", err)
		}
		menu := core.NewRecord(collection)
		menu.Set("dimensions", dimensions)
		return menu
	}

	tests := []struct {
		name       string
		dimensions string
		wantOK     bool
		wantWidth  int
		wantHeight int
	}{
		{name: "portrait", dimensions: `{"width":800,"height":1200,"landscape":false}`, wantOK: true, wantWidth: 800, wantHeight: 1200},
		{name: "landscape", dimensions: `{"width":1920,"height":600}`, wantOK: true, wantWidth: 1920, wantHeight: 600},
		{name: "missing field", dimensions: "", wantOK: false},
		{name: "invalid json", dimensions: "not-json", wantOK: false},
		{name: "zero width", dimensions: `{"width":0,"height":100}`, wantOK: false},
		{name: "negative height", dimensions: `{"width":100,"height":-5}`, wantOK: false},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result, ok := PeekOrientation(newMenu(tc.dimensions))
			if ok != tc.wantOK {
				t.Fatalf("unexpected ok flag, got %v want %v", ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if result.Width != tc.wantWidth || result.Height != tc.wantHeight {
				t.Fatalf("unexpected dimensions, got %dx%d want %dx%d", result.Width, result.Height, tc.wantWidth, tc.wantHeight)
			}
		})
	}
}

func TestPreviewSettingsForUsesOrientation(t *testing.T) {
	t.Parallel()

	if got, want := previewSettingsFor(dimensionsMenu(t, `{"width":2000,"height":1000}`)), snapotter.LandscapePreviewSettings; got != want {
		t.Fatalf("expected landscape preview settings, got %v want %v", got, want)
	}
	if got, want := previewSettingsFor(dimensionsMenu(t, `{"width":1000,"height":2000}`)), snapotter.PortraitPreviewSettings; got != want {
		t.Fatalf("expected portrait preview settings, got %v want %v", got, want)
	}
	if got, want := previewSettingsFor(dimensionsMenu(t, ``)), snapotter.PortraitPreviewSettings; got != want {
		t.Fatalf("expected portrait fallback without dimensions, got %v want %v", got, want)
	}
}

func TestUpdatePdfMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		source     any
		equal      bool
		wantStored bool
	}{
		{name: "copies new metadata", source: pdfinfo.Metadata{Title: "Menü", ModDate: "D:20260101"}, wantStored: true},
		{name: "ignores non-metadata source", source: "not-metadata", wantStored: false},
		{name: "ignores equal metadata", source: pdfinfo.Metadata{Title: "Menü", ModDate: "D:20260101"}, wantStored: false, equal: true},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			app := newTestApp(t)
			m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler)}

			latest := newMenuRecord(t, app, "")
			source := newMenuRecord(t, app, "")

			if tc.equal {
				meta := pdfinfo.Metadata{Title: "Menü", ModDate: "D:20260101"}
				latest.Set("pdf_metadata", meta)
			}
			source.Set("pdf_metadata", tc.source)

			m.updatePdfMetadata(latest, source)
		})
	}
}

func TestEnqueueScheduledSkipsHolidayAndRestDay(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	scraper := NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)

	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler), scraper: scraper}

	today := time.Now()
	restDay := today.Weekday().String()

	rest := createUploadRestaurantFor(t, app, "scheduled")
	holidayRecord, err := app.FindRecordById("restaurants", rest.ID)
	if err != nil {
		t.Fatalf("failed to load restaurant: %v", err)
	}
	holidayRecord.Set("holiday_until", today.AddDate(0, 0, 2).Format("2006-01-02"))
	holidayRecord.Set("rest_days", []string{restDay})
	if err := app.Save(holidayRecord); err != nil {
		t.Fatalf("failed to save restaurant: %v", err)
	}

	m.enqueueScheduled([]*restaurant.Restaurant{rest})
}

func TestEnqueueScheduledClearsExpiredHoliday(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	scraper := NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)

	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler), scraper: scraper}

	rest := createUploadRestaurantFor(t, app, "expired-holiday")

	record, err := app.FindRecordById("restaurants", rest.ID)
	if err != nil {
		t.Fatalf("failed to load restaurant: %v", err)
	}
	record.Set("holiday_until", "2000-01-01")
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to save restaurant: %v", err)
	}

	m.enqueueScheduled([]*restaurant.Restaurant{rest})

	reloaded, err := app.FindRecordById("restaurants", rest.ID)
	if err != nil {
		t.Fatalf("failed to reload restaurant: %v", err)
	}
	if got := reloaded.GetString("holiday_until"); got != "" {
		t.Fatalf("expected expired holiday to be cleared, got %q", got)
	}
}

func TestEnqueueScheduledSkipsClosedDay(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	scraper := NewScraper(app, nil, time.Minute)
	t.Cleanup(scraper.Close)

	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler), scraper: scraper}

	rest := createUploadRestaurantFor(t, app, "rest-day")

	record, err := app.FindRecordById("restaurants", rest.ID)
	if err != nil {
		t.Fatalf("failed to load restaurant: %v", err)
	}
	record.Set("rest_days", []string{time.Now().Weekday().String()})
	if err := app.Save(record); err != nil {
		t.Fatalf("failed to save restaurant: %v", err)
	}

	refreshed, err := restaurant.GetRestaurant(app, rest.ID)
	if err != nil {
		t.Fatalf("failed to reload restaurant: %v", err)
	}

	m.enqueueScheduled([]*restaurant.Restaurant{refreshed})

	if got := scraper.StatusForRestaurant(rest.ID); got != ScrapeStatusIdle {
		t.Fatalf("expected closed restaurant to stay idle, got %q", got)
	}
}

func TestMenuCreateHookTrimsRetentionAndUpdatesLastCheck(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	bindTelegramMenuStubs(t, app)

	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler)}

	app.OnRecordAfterCreateSuccess("menus").BindFunc(m.onMenuAfterCreateSuccess)

	r := createUploadRestaurant(t, app, "retention-hook")

	for range 12 {
		saveMenuRecord(t, app, r.ID, "menu.png")
	}

	limit, err := m.menuRetentionLimit()
	if err != nil {
		t.Fatalf("failed to read retention limit: %v", err)
	}

	menus, err := app.FindRecordsByFilter("menus", "restaurant = {:id}", "-created", 0, 0, dbxParams(r.ID))
	if err != nil {
		t.Fatalf("failed to list menus: %v", err)
	}
	if len(menus) != limit {
		t.Fatalf("expected retention to keep %d menus, got %d", limit, len(menus))
	}

	record, err := app.FindRecordById("restaurants", r.ID)
	if err != nil {
		t.Fatalf("failed to reload restaurant: %v", err)
	}

	ids, ok := record.Get("menus").([]string)
	if !ok || len(ids) != limit {
		t.Fatalf("expected the menus relation to hold %d ids, got %v", limit, record.Get("menus"))
	}

	checkLastCheckStatus(t, record, restaurant.LastCheckStatusSuccess)
}

func TestMenuCreateHookSkipsMissingRestaurant(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler)}

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	record := core.NewRecord(menusCollection)

	runAfterCreateHook(t, m, record)
}

func TestMenuCreateHookToleratesUnknownRestaurant(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	m := &Mittag{app: app, logger: slog.New(slog.DiscardHandler)}

	menusCollection, err := app.FindCachedCollectionByNameOrId("menus")
	if err != nil {
		t.Fatalf("failed to find menus collection: %v", err)
	}
	record := core.NewRecord(menusCollection)
	record.Set("restaurant", "missing-restaurant-id")

	runAfterCreateHook(t, m, record)
}
