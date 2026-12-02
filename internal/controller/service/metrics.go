package service

import "github.com/prometheus/client_golang/prometheus"

type Metrics struct {
	Registry                *prometheus.Registry
	Requests, Notifications prometheus.Counter
	Active                  prometheus.Gauge
	Errors                  *prometheus.CounterVec
	Duration                *prometheus.HistogramVec
}

func NewMetrics() *Metrics {
	m := &Metrics{Registry: prometheus.NewRegistry(),
		Requests:      prometheus.NewCounter(prometheus.CounterOpts{Name: "chat_requests_total", Help: "Successfully processed chat operations"}),
		Notifications: prometheus.NewCounter(prometheus.CounterOpts{Name: "chat_notifications_total", Help: "Messages accepted by notification polling"}),
		Active:        prometheus.NewGauge(prometheus.GaugeOpts{Name: "chat_active_users", Help: "Currently connected sessions"}),
		Errors:        prometheus.NewCounterVec(prometheus.CounterOpts{Name: "chat_errors_total", Help: "Failed chat operations"}, []string{"operation"}),
		Duration:      prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "chat_request_duration_seconds", Help: "Chat operation duration"}, []string{"operation"})}
	m.Registry.MustRegister(m.Requests, m.Notifications, m.Active, m.Errors, m.Duration)
	return m
}
