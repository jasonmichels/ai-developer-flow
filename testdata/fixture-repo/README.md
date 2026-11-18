# Throwaway shipping fixture

This source is intentionally defective: `ShippingCost(100)` returns 10. Its tests initially fail. Copy this directory into a temporary location and initialize a new Git repository before running a workflow demonstration. Never register or modify a production repository for the first demo.

The defect is the strict `> 100` comparison; the approved behavior uses `>= 100`. `TICKET.md` also contains deliberately ambiguous extra scope so the demonstration must retain a human scope decision before implementation.

The nested `go.mod` keeps this intentionally failing fixture out of the platform's normal `go test ./...`. Run its checks explicitly from the copied fixture using `go test ./...`.
