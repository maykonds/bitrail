package proc

import (
	"os"
	"strconv"
	"testing"
)

func TestAlive(t *testing.T) {
	if !Alive(Self()) {
		t.Fatal("current process must be alive")
	}
	for _, token := range []string{"", "abc", "0:1", "999999999:1"} {
		if Alive(token) {
			t.Fatalf("token %q must be dead", token)
		}
	}
	if Alive(strconv.Itoa(os.Getpid()) + ":reused") {
		t.Fatal("a reused PID with another start time must be dead")
	}
}
