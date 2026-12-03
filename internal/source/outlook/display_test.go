package outlook

import (
	"reflect"
	"testing"
)

func TestPicturesAreMatchedByContentIDFirstAndByNameForAttachmentsWithoutOne(t *testing.T) {
	atts := []attInfo{
		{Position: 1, Name: "logo.png", ContentID: "logo@01d9"},
		{Position: 2, Name: "image001.png"},                   // old mail: no content id; the HTML says image001.png@01D9...
		{Position: 3, Name: "image001.png", ContentID: "x@y"}, // has its own id, so a name does not take it
		{Position: 4, Name: "report.pdf"},
		{Position: 5, Name: ""},
	}
	refs := []string{"logo@01d9", "image001.png@01d9f7e2.5c8e7f10", "x@y", "report.pdf@1", "nothing@x", "@x"}
	got := matchInline(refs, atts)
	want := map[int][]string{
		1: {"logo@01d9"},
		2: {"image001.png@01d9f7e2.5c8e7f10"},
		3: {"x@y"},
		4: {"report.pdf@1"}, // matched by name too: the content pass decides by type whether it is saved
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSeveralReferencesCanAnswerOneAttachmentAndOneNameTakesTheFirstOfSeveral(t *testing.T) {
	atts := []attInfo{{Position: 1, Name: "a.png", ContentID: "id1"}, {Position: 2, Name: "b.png"}, {Position: 3, Name: "b.png"}}
	got := matchInline([]string{"id1", "b.png@2", "b.png@1", "id1"}, atts)
	if !reflect.DeepEqual(got[1], []string{"id1", "id1"}) && !reflect.DeepEqual(got[1], []string{"id1"}) {
		t.Errorf("%v", got[1])
	}
	if !reflect.DeepEqual(got[2], []string{"b.png@1", "b.png@2"}) || len(got[3]) != 0 {
		t.Errorf("the references are sorted, and the first attachment of that name has them: %v", got)
	}
}

func TestNoReferencesOrNoAttachmentsMatchNothing(t *testing.T) {
	if got := matchInline(nil, []attInfo{{Position: 1, Name: "a.png"}}); len(got) != 0 {
		t.Errorf("%v", got)
	}
	if got := matchInline([]string{"a.png@1"}, nil); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestContentKeyIsTheFormOfTheReferences(t *testing.T) {
	for in, want := range map[string]string{"<Image001.PNG@01D9>": "image001.png@01d9", "  logo@x ": "logo@x", "": ""} {
		if got := contentKey(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
