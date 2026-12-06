package league

import "gridiron-2000/internal/notify"

// NotificationReceipt is the PII-free outcome of one notification batch.
// Queued means durably accepted for email delivery; it does not mean the
// provider or recipient accepted it. Pushed counts recipients whose device
// notifications were dispatched asynchronously, not confirmed deliveries.
type NotificationReceipt struct {
	Requested            int  `json:"requested"`
	Queued               int  `json:"queued"`
	Pushed               int  `json:"push_queued"`
	PreferenceSuppressed int  `json:"preference_suppressed"`
	AlreadyRecorded      int  `json:"already_recorded"`
	LedgerFailures       int  `json:"ledger_failures"`
	QueueDrops           int  `json:"queue_drops"`
	TransportDisabled    bool `json:"transport_disabled"`
	TransportNotWired    bool `json:"transport_not_wired"`
}

func (r *NotificationReceipt) merge(other NotificationReceipt) {
	r.Requested += other.Requested
	r.Queued += other.Queued
	r.Pushed += other.Pushed
	r.PreferenceSuppressed += other.PreferenceSuppressed
	r.AlreadyRecorded += other.AlreadyRecorded
	r.LedgerFailures += other.LedgerFailures
	r.QueueDrops += other.QueueDrops
	r.TransportDisabled = r.TransportDisabled || other.TransportDisabled
	r.TransportNotWired = r.TransportNotWired || other.TransportNotWired
}

func (s *Service) notificationTransport() (*notify.Queue, bool) {
	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	return s.notifyQueue, s.notifyTransportEnabled
}

func (s *Service) notificationTransportReceipt() NotificationReceipt {
	queue, enabled := s.notificationTransport()
	return NotificationReceipt{
		TransportDisabled: queue != nil && !enabled,
		TransportNotWired: queue == nil,
	}
}
