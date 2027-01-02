package mockable

import "testing"

var _ Client = (*MockClient)(nil)

// Test passes if it compiles.
func Test(t *testing.T) {}
