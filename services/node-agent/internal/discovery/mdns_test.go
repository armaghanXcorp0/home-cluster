package discovery

import "testing"

func TestIsPrivateAddress(t *testing.T) {
	tests := []struct {
		address string
		want    bool
	}{
		{address: "192.168.1.15", want: true},
		{address: "10.0.0.2", want: true},
		{address: "127.0.0.1", want: true},
		{address: "169.254.10.5", want: true},
		{address: "8.8.8.8", want: false},
		{address: "not-an-ip", want: false},
	}
	for _, test := range tests {
		if got := IsPrivateAddress(test.address); got != test.want {
			t.Errorf("IsPrivateAddress(%q) = %v, want %v", test.address, got, test.want)
		}
	}
}
