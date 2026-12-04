package app.uniclipboard.e2e.clipboard;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.os.Bundle;
import android.view.Gravity;
import android.widget.TextView;

public final class ClipboardFixture extends Activity {
    private TextView status;
    private boolean written;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        status = new TextView(this);
        status.setGravity(Gravity.CENTER);
        status.setText("Clipboard fixture waiting for focus");
        setContentView(status);
    }

    @Override
    public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);
        if (!focused) return;
        ClipboardManager clipboard = getSystemService(ClipboardManager.class);
        String input = getIntent().getStringExtra("clipboardText");
        if (input != null && !written) {
            clipboard.setPrimaryClip(ClipData.newPlainText("Unic E2E synthetic value", input));
            written = true;
        }
        ClipData actual = clipboard.getPrimaryClip();
        String value = actual == null || actual.getItemCount() == 0
                ? "(empty)" : actual.getItemAt(0).coerceToText(this).toString();
        status.setText("Clipboard: " + value);
    }
}
