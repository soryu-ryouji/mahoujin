package scheduler

import (
	"strings"
	"testing"

	"mahoujin/server/internal/model"
	"mahoujin/server/internal/provider"
)

func TestArtifactNameUsesJobTitle(t *testing.T) {
	job := model.Job{Input: []byte(`{"title":"  雨停之后  ","prompt":"rain drops"}`)}
	title := jobArtifactTitle(job)
	if title != "雨停之后" {
		t.Fatalf("title = %q", title)
	}
	remote := provider.RemoteArtifact{Name: "sfx_00001_.mp3"}
	if got := artifactName(title, remote, 0, 1); got != "雨停之后.mp3" {
		t.Fatalf("single artifact name = %q", got)
	}
	if got := artifactName(title, remote, 0, 2); got != "雨停之后-01.mp3" {
		t.Fatalf("first of two artifacts name = %q", got)
	}
}

func TestArtifactNameFallsBackWithoutTitle(t *testing.T) {
	if got := jobArtifactTitle(model.Job{Input: []byte(`{"prompt":"rain drops"}`)}); got != "" {
		t.Fatalf("title without title field = %q", got)
	}
	if got := artifactName("", provider.RemoteArtifact{Name: "sfx_00001_.mp3"}, 0, 1); got != "" {
		t.Fatalf("name without title = %q", got)
	}
}

func TestSafeFileNameRemovesUnsafeCharacters(t *testing.T) {
	name := safeFileName("  a/b:c*?\"<>|\ttitle.  ")
	if strings.ContainsAny(name, `<>:"/\|?*`) {
		t.Fatalf("unsafe filename = %q", name)
	}
	if name != "a-b-c------title" {
		t.Fatalf("sanitized filename = %q", name)
	}
	long := safeFileName(strings.Repeat("曲", 120))
	if len([]rune(long)) != 80 {
		t.Fatalf("long title length = %d", len([]rune(long)))
	}
	if got := safeFileName(" . "); got != "" {
		t.Fatalf("blank title = %q", got)
	}
}
