package api

// DeviceID is stable across processes and restarts.
type DeviceID string

// OperationID names an asynchronous operation of one instance.
type OperationID string

// RequestID is chosen by the caller to make a request idempotent.
type RequestID string

// HistoryID identifies a persistent history record.
type HistoryID string

// ItemID names one processed item inside this Engine instance. It differs
// from ContentID and from the persistent HistoryID.
type ItemID string

// ReceiptID names an entry of the received list.
type ReceiptID string

type ContentID string

type PartID string

type LeaseID string
