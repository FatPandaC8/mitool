package check

import (
	"context"
	"testing"
)

func TestRunAndWorst(t *testing.T) {
	rs := Run(context.Background(), []Check{
		{Name: "a", Run: func(context.Context) []Result { return []Result{{Status: OK}, {Status: Drift}} }},
		{Name: "b", Run: func(context.Context) []Result { return []Result{{Status: Warn}} }},
	})
	if len(rs) != 3 || Worst(rs) != Drift || Worst(nil) != OK {
		t.Fatalf("rs = %+v", rs)
	}
	if Fail.String() != "FAIL" {
		t.Fatal(Fail.String())
	}
}
