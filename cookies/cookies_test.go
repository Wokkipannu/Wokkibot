package cookies

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wokkibot/database"
)

const ytCookies = "# Netscape HTTP Cookie File\n" +
	"# comment\n\n" +
	".youtube.com\tTRUE\t/\tTRUE\t4102444800\tSID\tabc\n" +
	"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1000\tOLD\tx\n" +
	"www.youtube.com\tFALSE\t/\tfalse\t0\tPREF\tf1=a b\r\n"

func TestNormalize(t *testing.T) {
	out, cs, err := Normalize(ytCookies)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 3 {
		t.Fatalf("want 3 cookies, got %d", len(cs))
	}
	if !strings.Contains(out, "#HttpOnly_.youtube.com\tTRUE") || !strings.Contains(out, "\tFALSE\t0\tPREF\tf1=a b\n") {
		t.Fatalf("unexpected output:\n%s", out)
	}
	s := Summarize(cs, time.Unix(2000, 0))
	if s.Count != 3 || s.Expired != 1 || s.Session != 1 || len(s.Domains) != 2 {
		t.Fatalf("bad summary %+v", s)
	}
	if DefaultServiceName(cs) != "youtube.com" {
		t.Fatalf("bad default name %q", DefaultServiceName(cs))
	}
}

func TestNormalizeRepairsSpaces(t *testing.T) {
	out, cs, err := Normalize(".x.com  TRUE  /  TRUE  4102444800  auth_token  val with space")
	if err != nil || len(cs) != 1 {
		t.Fatal(err)
	}
	if out != ".x.com\tTRUE\t/\tTRUE\t4102444800\tauth_token\tval with space\n" {
		t.Fatalf("got %q", out)
	}
}

func TestNormalizeRejects(t *testing.T) {
	for _, in := range []string{"", "# only comments\n", "not a cookie file", ".a.com\tMAYBE\t/\tTRUE\t0\tn\tv"} {
		if _, _, err := Normalize(in); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}

func TestSaveListMerge(t *testing.T) {
	dir := t.TempDir()
	if err := database.Initialize(database.Config{DatabaseURL: "file:" + filepath.Join(dir, "test.db")}); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(wd)

	merged := filepath.Join(dir, "merged.txt")
	if ok, err := WriteMerged(merged); err != nil || ok {
		t.Fatalf("empty merge: ok=%v err=%v", ok, err)
	}

	os.WriteFile(LegacyPath, []byte(".legacy.com\tTRUE\t/\tTRUE\t0\tL\t1\n"), 0600)
	if LegacySummary() == nil {
		t.Fatal("legacy summary missing")
	}

	yt, err := Save("", ytCookies)
	if err != nil {
		t.Fatal(err)
	}
	if yt.Service != "youtube.com" {
		t.Fatalf("service %q", yt.Service)
	}
	if _, err := Save("Instagram", ".instagram.com\tTRUE\t/\tTRUE\t4102444800\tsessionid\told\n"); err != nil {
		t.Fatal(err)
	}
	// Updating the same service replaces it.
	if _, err := Save("Instagram", ".instagram.com\tTRUE\t/\tTRUE\t4102444800\tsessionid\tnew\n"); err != nil {
		t.Fatal(err)
	}

	list, err := List()
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v %+v", err, list)
	}
	if list[0].Service != "Instagram" || list[0].UpdatedAt.IsZero() {
		t.Fatalf("bad list entry %+v", list[0])
	}

	if ok, err := WriteMerged(merged); err != nil || !ok {
		t.Fatalf("merge: ok=%v err=%v", ok, err)
	}
	data, _ := os.ReadFile(merged)
	got := string(data)
	for _, want := range []string{"# Netscape HTTP Cookie File", ".legacy.com", "sessionid\tnew", "SID\tabc"} {
		if !strings.Contains(got, want) {
			t.Errorf("merged file missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "sessionid\told") {
		t.Error("old instagram cookies still present")
	}
	if strings.Index(got, ".legacy.com") > strings.Index(got, "SID\tabc") {
		t.Error("legacy cookies must come before panel cookies")
	}

	if err := Delete(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := Delete(list[0].ID); err == nil {
		t.Error("expected error deleting twice")
	}
}
