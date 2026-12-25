package fetcher

import (
	"fmt"
	"maps"
	"testing"
)

// TestUnreadCountsTakeOneRoundTripPerBatch: without LIST-STATUS, each folder
// used to take one. A folder that the server refuses must not cost the others
// their counts.
func TestUnreadCountsTakeOneRoundTripPerBatch(t *testing.T) {
	const count = 2*statusBatchSize + 20
	want := map[string]uint32{}
	srv := &moveServer{}
	for i := range count {
		name := fmt.Sprintf("Folder %d", i)
		srv.list = append(srv.list, fmt.Sprintf(`() "/" %q`, name))
		if i != 7 && i != 60 { // refused below
			want[name] = uint32(i + 1)
		}
	}
	srv.list = append(srv.list, `(\Noselect) "/" "Not a folder"`)
	folderOf := func(cmd string) (i int, ok bool) {
		n, _ := fmt.Sscanf(cmd, `STATUS "Folder %d" (UNSEEN)`, &i)
		return i, n == 1
	}
	srv.answer = func(_ int, cmd string) string {
		i, ok := folderOf(cmd)
		switch {
		case !ok:
			return usual
		case i == 7:
			return "TAG NO not allowed"
		case i == 60:
			return "TAG BAD not understood"
		}
		return fmt.Sprintf("* STATUS \"Folder %d\" (UNSEEN %d)\r\nTAG OK done", i, i+1)
	}
	srv.hold = func(cmd string) bool {
		i, ok := folderOf(cmd)
		return ok && (i+1)%statusBatchSize != 0 && i+1 != count
	}
	account := startMoveIMAPServer(t, srv)

	folders, err := FetchFolders(account)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]uint32{}
	for _, folder := range folders {
		if folder.Unread > 0 {
			got[folder.Name] = folder.Unread
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("unread = %v, want %v", got, want)
	}
	if n := srv.count("STATUS"); n != count {
		t.Errorf("sent %d STATUS commands, want one for each of %d folders", n, count)
	}
	if n := keptConns(account); n != 1 {
		t.Errorf("%d connections kept, want 1", n)
	}
	srv.commands(t)
}
