package app

import "testing"

func TestHealthPort(t *testing.T) {
	http := Port{Name: "http", ContainerPort: 8080}
	admin := Port{Name: "admin", ContainerPort: 9000}
	tests := []struct {
		name string
		svc  Service
		want Port
		ok   bool
	}{
		{"the check's own port", Service{Ports: []Port{http, admin}, Health: &HealthCheck{Port: "admin"}, Domains: []Domain{{Port: "http"}}}, admin, true},
		{"the domains' port", Service{Ports: []Port{admin, http}, Health: &HealthCheck{}, Domains: []Domain{{Port: "http"}}}, http, true},
		{"the only port", Service{Ports: []Port{http}, Health: &HealthCheck{}}, http, true},
		{"two ports and nothing says which", Service{Ports: []Port{http, admin}, Health: &HealthCheck{}}, Port{}, false},
		{"no check", Service{Ports: []Port{http}}, Port{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.svc.HealthPort()
			if got != tc.want || ok != tc.ok {
				t.Errorf("HealthPort = %+v, %v; want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
