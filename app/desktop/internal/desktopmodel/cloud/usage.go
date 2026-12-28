package cloud

type Level uint8

const (
	Normal Level = iota
	Warning
	Exhausted
)

type Quota struct {
	Percent             float64
	Remaining, MaxBytes int64
	Level               Level
}

// Usage contains the quota and billing dates shown by Desktop. No account
// identity or credentials enter the presentation state.
type Usage struct {
	Tier, PeriodEnd                                         string
	QuotaBytes, UsedBytes, RemainingBytes, MaxTransferBytes int64
}
