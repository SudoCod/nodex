package web

import (
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestFSAlwaysHasAnIndexPage(t *testing.T) {
	data, err := fs.ReadFile(FS(), "index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	if os.Getenv("NODEX_REQUIRE_DASHBOARD") != "" && !Built() {
		t.Fatal("NODEX_REQUIRE_DASHBOARD is set but the dashboard wasn't embedded; run npm run build in web/ui first")
	}
	if Built() {
		if !strings.Contains(page, `id="scene"`) {
			t.Error("built dashboard doesn't look like the Nodex dashboard")
		}
	} else if !strings.Contains(page, "npm run build") {
		t.Error("fallback page should explain how to build the dashboard")
	}
}
