package storage

import "testing"

func TestPathUnder(t *testing.T) {
	tests := []struct {
		path, prefix string
		want         bool
	}{
		{"/anything", "/", true},
		{"/api", "/api", true},
		{"/api/users", "/api", true},
		{"/apiary", "/api", false},
		{"/", "/api", false},
	}
	for _, tt := range tests {
		if got := PathUnder(tt.path, tt.prefix); got != tt.want {
			t.Errorf("PathUnder(%q, %q) = %v, want %v", tt.path, tt.prefix, got, tt.want)
		}
	}
}

func TestKeyUnder(t *testing.T) {
	if !KeyUnder("/img/a.png?w=100", "/img") {
		t.Error("query string must be ignored")
	}
	if KeyUnder("/images/a.png", "/img") {
		t.Error("/images is not under /img")
	}
}
