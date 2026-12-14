package domain

import "testing"

func TestCoreServicesExcludesRetiredNATS(t *testing.T) {
	services := CoreServices()
	if len(services) != 3 {
		t.Fatalf("len(CoreServices()) = %d, want 3", len(services))
	}
	for _, svc := range services {
		if svc.Name == "NATS" || svc.Port == 10006 {
			t.Fatalf("retired NATS service still present: %+v", svc)
		}
	}
}
