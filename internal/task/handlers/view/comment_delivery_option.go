package view

// WithDeliveries lets the report card show the task's delivery (merged PR,
// deployed to prod) as machine evidence (HERO-254).
func WithDeliveries(r DeliveryReader) CommentOption {
	return func(h *CommentHandler) { h.deliveries = r }
}
