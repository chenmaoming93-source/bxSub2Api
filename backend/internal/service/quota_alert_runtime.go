package service

import "github.com/Wei-Shaw/sub2api/internal/config"

type QuotaAlertRuntime struct {
	Service *QuotaAlertService
}

func NewQuotaAlertRuntime(cfg *config.Config, store QuotaAlertStore) *QuotaAlertRuntime {
	runtime := &QuotaAlertRuntime{Service: NewQuotaAlertService(cfg, store)}
	if cfg != nil && cfg.TokenQuotaAlert.Enabled {
		setDefaultQuotaAlertService(runtime.Service)
		runtime.Start()
	}
	return runtime
}

func (r *QuotaAlertRuntime) Start() {
	if r != nil && r.Service != nil {
		r.Service.Start()
	}
}

func (r *QuotaAlertRuntime) Stop() {
	if r != nil && r.Service != nil {
		clearDefaultQuotaAlertService(r.Service)
		r.Service.Stop()
	}
}
