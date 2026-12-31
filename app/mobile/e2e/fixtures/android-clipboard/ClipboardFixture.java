package app.uniclipboard.e2e.clipboard;

import android.app.Activity;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.ClipDescription;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.view.Gravity;
import android.widget.TextView;

import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;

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

    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        written = false;
        onWindowFocusChanged(hasWindowFocus());
    }

    @Override
    public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);
        if (!focused) return;
        ClipboardManager clipboard = getSystemService(ClipboardManager.class);
        if (getIntent().getBooleanExtra("readGeneration", false)) {
            ClipDescription description = clipboard.getPrimaryClipDescription();
            long timestamp = android.os.Build.VERSION.SDK_INT >= 26 && description != null
                    ? description.getTimestamp() : 0;
            status.setText("Generation " + timestamp);
            return;
        }
        String input = getIntent().getStringExtra("clipboardText");
        String image = getIntent().getStringExtra("clipboardImage");
        if (image != null && !written) {
            String advertised = getIntent().getStringExtra("clipboardMimes");
            String[] mimes = advertised == null ? new String[]{ImageProvider.mimeFor(image)}
                    : advertised.split(",");
            Uri uri = Uri.parse("content://" + ImageProvider.AUTHORITY + "/" + image);
            String receipt = getIntent().getStringExtra("writeReceipt");
            String label = receipt == null ? "Unic E2E synthetic image" : receipt;
            ClipData value = new ClipData(
                    new ClipDescription(label, mimes), new ClipData.Item(uri));
            if (getIntent().getBooleanExtra("multipleItems", false)) {
                value.addItem(new ClipData.Item(uri));
            }
            clipboard.setPrimaryClip(value);
            written = true;
            if (receipt != null) {
                ClipData actual = clipboard.getPrimaryClip();
                if (actual == null || !receipt.equals(actual.getDescription().getLabel())
                        || actual.getItemCount() != 1 || !uri.equals(actual.getItemAt(0).getUri())
                        || actual.getDescription().getMimeTypeCount() != mimes.length) {
                    status.setText("Clipboard readback failed");
                    return;
                }
                for (int i = 0; i < mimes.length; i++) {
                    if (!mimes[i].equals(actual.getDescription().getMimeType(i))) {
                        status.setText("Clipboard MIME readback failed");
                        return;
                    }
                }
                try (FileOutputStream out = openFileOutput("image-write", MODE_PRIVATE)) {
                    out.write(receipt.getBytes(StandardCharsets.US_ASCII));
                } catch (IOException error) {
                    status.setText("Clipboard receipt failed");
                    return;
                }
            }
            status.setText("Clipboard image: " + image);
            return;
        }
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
