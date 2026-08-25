package ts

import "testing"

// TestPbModule pins both shapes of the message-module import, because only one
// of them shows in the goldens.
//
// A tree whose file paths mirror its packages -- the convention
// docs/conventions.md states, and what every measured tree does -- gets a
// sibling import, and nothing about this is visible there. A tree that does
// not used to get that same sibling import, which resolved to nothing.
func TestPbModule(t *testing.T) {
	for _, tc := range []struct{ pkg, path, want string }{
		{"hday.oasys", "hday/oasys/robot.proto", "./robot_pb"},
		{"apptest", "apptest.proto", "../apptest_pb"},
		{"erasedtest", "erased.proto", "../erased_pb"},
		{"a", "shared/base.proto", "../shared/base_pb"},
		{"a.b", "a/b/c/deep.proto", "./c/deep_pb"},
		{"", "flat.proto", "./flat_pb"},
	} {
		if got := pbModule(tc.pkg, tc.path); got != tc.want {
			t.Errorf("pbModule(%q, %q) = %q, want %q", tc.pkg, tc.path, got, tc.want)
		}
	}
}
