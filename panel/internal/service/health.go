package service

// NodeHealth is a node's latest system report plus its recent traffic rate,
// as retained by the hub from stats reports. It lives in service so both the
// hub (which fills it) and the web layer (which renders it) can name it
// without importing each other. Known is false when the node is disconnected
// or has not reported system stats yet.
type NodeHealth struct {
	Known    bool
	CPU      float64 // percent
	MemUsed  int64
	MemTotal int64
	Uptime   int64   // seconds
	RateUp   float64 // bytes/sec, recent average over the last report interval
	RateDown float64
}
