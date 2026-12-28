package web

import (
	"io"
	"testing"

	"github.com/gorilla/websocket"
)

func TestSoakSocketClose(t *testing.T) {
	for _, code := range []int{1000, 1001, 1005, 1006, 1009, 1011} {
		if normalSocketClose(&websocket.CloseError{Code: code}) != (code == 1000 || code == 1001 || code == 1005) {
			t.Errorf("close classification %d", code)
		}
	}
	if normalSocketClose(io.ErrUnexpectedEOF) {
		t.Fatal("abrupt disconnect classified as normal")
	}
}
