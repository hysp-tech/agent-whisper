package desktop

import (
	"reflect"
	"testing"
)

func TestAppArgsLeavesCLIAlone(t *testing.T) {
	got := AppArgs([]string{"desktop", "main"})
	if !reflect.DeepEqual(got, []string{"desktop", "main"}) {
		t.Fatalf("got %v", got)
	}
}

func TestStripLaunchServices(t *testing.T) {
	got := stripLaunchServices([]string{"-psn_0_12345", "desktop"})
	if !reflect.DeepEqual(got, []string{"desktop"}) {
		t.Fatalf("got %v", got)
	}
}
