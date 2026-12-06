//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Network
#include <Network/Network.h>
#include <dispatch/dispatch.h>

static void unicTriggerLocalNetworkPrompt(void) {
	nw_browse_descriptor_t desc = nw_browse_descriptor_create_bonjour_service("_unic._udp", "local.");
	if (desc == NULL) {
		return;
	}
	nw_parameters_t params = nw_parameters_create();
	if (params == NULL) {
		nw_release(desc);
		return;
	}
	nw_parameters_set_include_peer_to_peer(params, true);
	nw_browser_t browser = nw_browser_create(desc, params);
	nw_release(desc);
	nw_release(params);
	if (browser == NULL) {
		return;
	}
	dispatch_queue_t queue = dispatch_get_global_queue(QOS_CLASS_UTILITY, 0);
	nw_browser_set_queue(browser, queue);
	nw_browser_set_state_changed_handler(browser, ^(nw_browser_state_t state, nw_error_t error) {
		(void)state;
		(void)error;
	});
	nw_browser_set_browse_results_changed_handler(browser, ^(nw_browse_result_t old_result, nw_browse_result_t new_result, bool batch_complete) {
		(void)old_result;
		(void)new_result;
		(void)batch_complete;
	});
	nw_browser_start(browser);
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2 * NSEC_PER_SEC)), queue, ^{
		nw_browser_cancel(browser);
		nw_release(browser);
	});
}
*/
import "C"

import "sync"

var localNetworkPromptOnce sync.Once

// requestLocalNetworkAccess starts a short Bonjour browse via Apple's
// Network.framework from the foreground GUI bundle process. Per Apple TN3179,
// this triggers macOS 15+ Local Network authorization so headless child
// processes (unicd) inherit local-network access for direct LAN P2P sync.
func requestLocalNetworkAccess() {
	localNetworkPromptOnce.Do(func() {
		C.unicTriggerLocalNetworkPrompt()
	})
}
