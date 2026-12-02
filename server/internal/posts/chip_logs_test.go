package posts

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Drznedaj/gde-je-macker/server/internal/httpapi"
	"github.com/Drznedaj/gde-je-macker/server/internal/storage"
)

func TestLogsNeverContainChipNumber(t *testing.T) {
	e := newEnv(t)
	buf := &syncBuf{}
	log := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := New(e.pool, storage.NewDisk(e.dir), log)
	h.spawn = func(f func()) { f() }
	h.store.chipKey = e.h.store.chipKey
	srv := httptest.NewServer(httpapi.NewRouter(e.pool, log, h.Mount))
	t.Cleanup(srv.Close)
	e.srv = srv
	e.h = h

	found, _ := e.create(chipPost("found", chipA))
	e.create(chipPost("lost", chipA))
	e.create(chipPost("lost", "12345"))               // 422 path
	e.create(chipPost("found", "941 0000 1234 5678")) // spaced form
	e.chipMsg(found.ID, chipA)
	e.chipMsg(found.ID, "9410000")
	e.do("PATCH", "/api/v1/posts/"+found.ID, found.ManageToken, map[string]any{"chip_number": chipB})

	logs := buf.String()
	if !strings.Contains(logs, "request") {
		t.Fatal("expected request logs")
	}
	for _, n := range []string{chipA, chipB, "941 0000", "9410000", "chip_number"} {
		if strings.Contains(logs, n) {
			t.Errorf("logs leak %q", n)
		}
	}
}
