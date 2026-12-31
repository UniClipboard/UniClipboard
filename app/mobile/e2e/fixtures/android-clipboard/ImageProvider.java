package app.uniclipboard.e2e.clipboard;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;

public final class ImageProvider extends ContentProvider {
    static final String AUTHORITY = "app.uniclipboard.e2e.clipboard.images";

    static String mimeFor(String name) {
        switch (name) {
            case "source.png": return "image/png";
            case "source.jpg": return "image/jpeg";
            case "source.tiff": return "image/tiff";
            case "animation.webp": return "image/webp";
            case "animation.gif": return "image/gif";
            case "still.heic": return "image/heic";
            case "still.heif": return "image/heif";
            case "still-alt.heif": return "image/heif";
            case "still-alt2.heif": return "image/heif";
            case "still-alt3.heif": return "image/heif";
            case "still-alt4.heif": return "image/heif";
            case "still-alt5.heif": return "image/heif";
            case "still-alt6.heif": return "image/heif";
            case "denied.heif": return "image/heif";
            case "oversize.heif": return "image/heif";
            default: throw new IllegalArgumentException("unknown synthetic image");
        }
    }

    private static String name(Uri uri) throws FileNotFoundException {
        String value = uri.getLastPathSegment();
        try {
            mimeFor(value);
            return value;
        } catch (IllegalArgumentException error) {
            throw new FileNotFoundException("unknown synthetic image");
        }
    }

    @Override public boolean onCreate() { return true; }

    @Override public String getType(Uri uri) {
        try { return mimeFor(name(uri)); }
        catch (FileNotFoundException error) { return null; }
    }

    @Override public Cursor query(Uri uri, String[] projection, String selection,
            String[] selectionArgs, String sortOrder) {
        try {
            String file = name(uri);
            String[] columns = projection == null
                    ? new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE} : projection;
            MatrixCursor cursor = new MatrixCursor(columns);
            Object[] row = new Object[columns.length];
            for (int i = 0; i < columns.length; i++) {
                if (OpenableColumns.DISPLAY_NAME.equals(columns[i])) row[i] = file;
                if (OpenableColumns.SIZE.equals(columns[i])) {
                    try (InputStream input = getContext().getAssets().open(file)) {
                        row[i] = input.available();
                    }
                }
            }
            cursor.addRow(row);
            return cursor;
        } catch (IOException error) { return null; }
    }

    @Override public ParcelFileDescriptor openFile(Uri uri, String mode)
            throws FileNotFoundException {
        if (!"r".equals(mode)) throw new FileNotFoundException("read only");
        String file = name(uri);
        if ("denied.heif".equals(file)) throw new SecurityException("synthetic denied");
        try {
            ParcelFileDescriptor[] pipe = ParcelFileDescriptor.createPipe();
            if ("oversize.heif".equals(file)) {
                new Thread(() -> {
                    try (OutputStream output = new ParcelFileDescriptor.AutoCloseOutputStream(pipe[1])) {
                        byte[] buffer = new byte[65536];
                        long remaining = (128L << 20) + 1L;
                        while (remaining > 0) {
                            int count = (int) Math.min(buffer.length, remaining);
                            output.write(buffer, 0, count);
                            remaining -= count;
                        }
                    } catch (IOException ignored) {
                        try { pipe[1].close(); } catch (IOException alsoIgnored) { }
                    }
                }, "synthetic-oversize-image-provider").start();
                return pipe[0];
            }
            new Thread(() -> {
                try (InputStream input = getContext().getAssets().open(file);
                     OutputStream output = new ParcelFileDescriptor.AutoCloseOutputStream(pipe[1])) {
                    byte[] buffer = new byte[65536];
                    int count;
                    while ((count = input.read(buffer)) != -1) output.write(buffer, 0, count);
                } catch (IOException ignored) {
                    try { pipe[1].close(); } catch (IOException alsoIgnored) { }
                }
            }, "synthetic-image-provider").start();
            return pipe[0];
        } catch (IOException error) {
            throw new FileNotFoundException(error.getMessage());
        }
    }

    @Override public Uri insert(Uri uri, ContentValues values) { throw new UnsupportedOperationException(); }
    @Override public int update(Uri uri, ContentValues values, String selection,
            String[] selectionArgs) { throw new UnsupportedOperationException(); }
    @Override public int delete(Uri uri, String selection, String[] selectionArgs) {
        throw new UnsupportedOperationException();
    }
}
