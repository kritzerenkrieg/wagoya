package router

import (
	"reflect"
	"testing"
)

// AC1: a merge line names the facts it absorbs, and its rewritten text.
func TestParseFactCompact(t *testing.T) {
	facts := map[int64]string{
		12: "Prefers: short replies",
		14: "Prefers: replies in Indonesian",
		15: "Alias: Ken",
		16: "Likes: chess",
	}
	reply := `Merging the two preference facts.
<merge ids="12, 14">Prefers: short replies in Indonesian</merge>
<merge ids="15,16">Alias: Ken who likes chess</merge>
<merge ids="99,12">Prefers: replies in Indonesian</merge>
<merge ids="16">Likes: chess</merge>`
	got := ParseFactCompact(reply, facts)
	want := []FactMerge{
		{IDs: []int64{12, 14}, Text: "Prefers: short replies in Indonesian"},
		{IDs: []int64{12}, Text: "Prefers: replies in Indonesian"}, // unknown 99 dropped
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// AC1: an empty, over-long or handle-carrying rewrite is refused, as is a
// merge with no ids.
func TestParseFactCompactRejects(t *testing.T) {
	facts := map[int64]string{1: "Likes: chess", 2: "Likes: go"}
	long := make([]rune, MaxCompactLen+1)
	for i := range long {
		long[i] = 'a'
	}
	reply := `<merge ids="">Likes: nothing</merge>
<merge ids="1,2">` + string(long) + `</merge>
<merge ids="1,2">   </merge>
<merge>Likes: chess and go</merge>
<merge ids="1,2">Likes: chess and go (P2)</merge>`
	got := ParseFactCompact(reply, facts)
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Text != "Likes: chess and go" || len(got[0].IDs) != 2 {
		t.Fatalf("handle not stripped or ids lost: %+v", got[0])
	}
}
