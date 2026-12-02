package outlook

import (
	"testing"

	"maillens/internal/source"
)

func TestAttachmentKindsOfOutlook(t *testing.T) {
	cases := map[int64]source.AttachmentKind{
		1:  source.AttachFile,  // olByValue
		4:  source.AttachLink,  // olByReference
		5:  source.AttachMail,  // olEmbeddeditem
		6:  source.AttachOther, // olOLE
		99: source.AttachOther,
	}
	for typ, want := range cases {
		if got := attachmentKind(typ); got != want {
			t.Errorf("OlAttachmentType %d is %v, want %v", typ, got, want)
		}
	}
}
