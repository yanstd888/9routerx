package headroom

import "testing"

func TestValidateContentBlocksRejectsEmptyStringReplacement(t *testing.T) {
	if validateContentBlocks("hello", "") {
		t.Fatal("non-empty string content replaced by empty string must be rejected")
	}
	if !validateContentBlocks("", "") {
		t.Fatal("empty string content may remain empty")
	}
	if !validateContentBlocks("hello", "short") {
		t.Fatal("non-empty string content may be compressed")
	}
}
