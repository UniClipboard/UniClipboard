package engine

import "bytes"

// Recovery tickets may appear in the clipboard after an intentional copy.
// Reject their text before a history item, processor, or send can acquire it.
func containsDERPRecoveryTicket(text []byte) bool {
	marker := []byte(endpointRecoveryPrefix)
	for {
		start := bytes.Index(text, marker)
		if start < 0 {
			return false
		}
		encoded := text[start+len(marker):]
		length := recoveryTokenLength(encoded)
		if length > 0 && length <= b64.EncodedLen(maxRecoveryTicketBytes) {
			if _, err := parseEndpointRecovery(string(text[start : start+len(marker)+length])); err == nil {
				return true
			}
		}
		text = encoded[length:]
	}
}

func recoveryTokenLength(text []byte) int {
	for i, c := range text {
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
			return i
		}
	}
	return len(text)
}
