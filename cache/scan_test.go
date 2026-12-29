package cache

import (
	"encoding/json/v2"
	"testing"
)

func TestFileEntryJSONHasOnlyItsPublicFields(t *testing.T) {
	data, err := json.Marshal(FileEntry{Path: "a", Size: 1, HasID: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"Path":"a","Size":1,"LastAccess":"0001-01-01T00:00:00Z"}`; string(data) != want {
		t.Errorf("got %s, want %s", data, want)
	}
}
