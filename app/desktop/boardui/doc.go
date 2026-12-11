// Package boardui implements the pinned BoardUI controls and resources on native mygo.
//
// Register fonts before the first window, then call Kit.Apply inside the view.
// Callers own control values and visibility as signals. Use retained element keys
// and register callbacks for user edits, activation and dismissal.
package boardui
