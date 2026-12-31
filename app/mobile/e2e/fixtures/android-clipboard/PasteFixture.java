package app.uniclipboard.e2e.clipboard;

import android.app.Activity;
import android.content.ClipData;
import android.view.ContentInfo;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.os.Bundle;
import android.widget.EditText;
import android.widget.TextView;

import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;

/** A separate receiving app. Only a platform Paste event can supply the input. */
public final class PasteFixture extends Activity {
    private EditText editor;
    private boolean attempted;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        editor = new EditText(this);
        editor.setShowSoftInputOnFocus(false);
        editor.setImportantForAutofill(EditText.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        editor.setOnReceiveContentListener(new String[]{"text/*", "image/png"}, (view, payload) -> {
            boolean match = false;
            try {
                ClipData clip = payload.getClip();
                match = payload.getSource() == ContentInfo.SOURCE_CLIPBOARD
                        && clip.getItemCount() == 1 && matches(clip.getItemAt(0));
            } catch (Exception ignored) {
                // Never include the supplied data or provider details in a failure.
            }
            show(match);
            return null;
        });
        setContentView(editor);
        editor.requestFocus();
    }

    @Override public void onWindowFocusChanged(boolean focus) {
        super.onWindowFocusChanged(focus);
        if (!focus || attempted || editor == null) return;
        attempted = true;
        if (!editor.onTextContextMenuItem(android.R.id.paste)) show(false);
    }

    private void show(boolean matched) {
        TextView result = new TextView(this);
        result.setText(matched ? "Paste matched" : "Paste failed");
        setContentView(result);
    }

    private boolean matches(ClipData.Item item) throws Exception {
        MessageDigest hash = MessageDigest.getInstance("SHA-256");
        if ("png".equals(getIntent().getStringExtra("kind"))) {
            if (item.getUri() == null || !"content".equals(item.getUri().getScheme())) return false;
            try (InputStream input = getContentResolver().openInputStream(item.getUri())) {
                Bitmap image = BitmapFactory.decodeStream(input);
                if (image == null || image.getWidth() != 48 || image.getHeight() != 32) return false;
                for (int y = 0; y < image.getHeight(); y++) {
                    for (int x = 0; x < image.getWidth(); x++) {
                        int pixel = image.getPixel(x, y);
                        hash.update((byte)(pixel >> 16));
                        hash.update((byte)(pixel >> 8));
                        hash.update((byte)pixel);
                        hash.update((byte)(pixel >> 24));
                    }
                }
            }
        } else {
            if (item.getText() == null || item.getUri() != null) return false;
            hash.update(item.getText().toString().getBytes(StandardCharsets.UTF_8));
        }
        StringBuilder digest = new StringBuilder();
        for (byte b : hash.digest()) digest.append(String.format("%02x", b & 255));
        return digest.toString().equals(getIntent().getStringExtra("digest"));
    }
}
