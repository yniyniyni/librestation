import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.content.ComponentName;
import android.media.MediaCodec;
import android.media.MediaExtractor;
import android.media.MediaFormat;
import android.os.IBinder;
import android.view.KeyEvent;
import java.io.BufferedReader;
import java.io.File;
import java.io.InputStreamReader;
import java.io.RandomAccessFile;
import java.lang.reflect.Method;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.util.ArrayList;
import java.util.List;
import java.util.Set;

/**
 * Root Bluetooth helper, run through app_process (see btctl.sh). Reads one command
 * per line from stdin and prints exactly one JSON line per command on stdout
 * ({"ok":true,...} or {"ok":false,"error":"..."}); logs go to stderr.
 *
 *   visible <secs>      discoverable (the firmware ignores the timeout: send connectable later)
 *   connectable         connectable, not discoverable
 *   off                 not connectable, not discoverable, and every connected device disconnected
 *   name <name...>      adapter name (the rest of the line)
 *   list                paired devices plus "scan" (int scan mode) and "name"
 *   forget <addr>       remove the bond
 *   confirm <addr>    accept a pairing request
 *   decode <in> <out>   audio file (e.g. Opus) to 16-bit PCM WAV
 *   key <code>          media transport command on the Bluetooth A2DP sink MediaSession
 */
public class BtCtl {
    static BluetoothAdapter adapter;
    static Method setScanMode2, setScanMode1, isConnected, removeBond, disconnectDevice;

    public static void main(String[] args) throws Exception {
        adapter = BluetoothAdapter.getDefaultAdapter();
        setScanMode2 = BluetoothAdapter.class.getMethod("setScanMode", int.class, int.class);
        setScanMode1 = BluetoothAdapter.class.getMethod("setScanMode", int.class);
        isConnected = BluetoothDevice.class.getMethod("isConnected");
        removeBond = BluetoothDevice.class.getMethod("removeBond");
        try {
            // Vendor (Amlogic) addition: drops the ACL link and with it every profile.
            disconnectDevice = BluetoothDevice.class.getMethod("disconnectDevice");
        } catch (Throwable t) {
            System.err.println("no BluetoothDevice.disconnectDevice: " + t);
        }
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in));
        for (String line; (line = in.readLine()) != null; ) {
            line = line.trim();
            if (line.isEmpty()) continue;
            String reply;
            try {
                reply = handle(line);
            } catch (Throwable t) {
                Throwable c = t.getCause() != null ? t.getCause() : t;
                System.err.println("command failed: " + line);
                c.printStackTrace();
                reply = err(c.toString());
            }
            System.out.println(reply);
            System.out.flush();
        }
    }

    static String handle(String line) throws Exception {
        String[] p = line.split("\\s+", 2);
        String cmd = p[0], rest = p.length > 1 ? p[1].trim() : "";
        switch (cmd) {
            case "visible": {
                int secs;
                try {
                    secs = Integer.parseInt(rest);
                } catch (NumberFormatException e) {
                    return err("usage: visible <secs>");
                }
                if (secs < 0) return err("usage: visible <secs>");
                return result((Boolean) setScanMode2.invoke(adapter,
                        BluetoothAdapter.SCAN_MODE_CONNECTABLE_DISCOVERABLE, secs));
            }
            case "connectable":
                return result((Boolean) setScanMode1.invoke(adapter, BluetoothAdapter.SCAN_MODE_CONNECTABLE));
            case "off":
                return off();
            case "name":
                if (rest.isEmpty()) return err("usage: name <name>");
                return result(adapter.setName(rest));
            case "list":
                return list();
            case "forget": {
                BluetoothDevice d = device(rest);
                if (d == null) return err("unknown device: " + rest);
                return result((Boolean) removeBond.invoke(d));
            }
            case "confirm": {
                BluetoothDevice d = device(rest);
                if (d == null) return err("unknown device: " + rest);
                return result(d.setPairingConfirmation(true));
            }
            case "decode": {
                String[] f = rest.split("\\s+");
                if (f.length != 2) return err("usage: decode <in> <out>");
                try {
                    decode(f[0], f[1]);
                } catch (Throwable t) {
                    new File(f[1]).delete();
                    throw t;
                }
                return "{\"ok\":true}";
            }
            case "key": {
                int code;
                try {
                    code = Integer.parseInt(rest);
                } catch (NumberFormatException e) {
                    return err("usage: key <code>");
                }
                if (code <= 0) return err("usage: key <code>");
                return key(code);
            }
            default:
                return err("unknown command: " + cmd);
        }
    }

    static Class<?> sessionControllerClass, sessionCallbackClass;
    static Method getService, sessionManagerAsInterface, getSessions,
            sessionControllerAsInterface, getPackageName, getTag;

    // Sends a transport command directly to the com.android.bluetooth MediaSession.
    // InputManager key injection is dropped because Media button session is null for A2DP sink.
    static String key(int code) throws Exception {
        String action;
        switch (code) {
            case KeyEvent.KEYCODE_MEDIA_PLAY:
                action = "play";
                break;
            case KeyEvent.KEYCODE_MEDIA_PAUSE:
                action = "pause";
                break;
            case KeyEvent.KEYCODE_MEDIA_NEXT:
                action = "next";
                break;
            case KeyEvent.KEYCODE_MEDIA_PREVIOUS:
                action = "previous";
                break;
            default:
                return err("unsupported media key: " + code);
        }
        if (getService == null) {
            Class<?> smStub = Class.forName("android.media.session.ISessionManager$Stub");
            sessionManagerAsInterface = smStub.getMethod("asInterface", IBinder.class);
            Class<?> sm = Class.forName("android.media.session.ISessionManager");
            getSessions = sm.getMethod("getSessions", ComponentName.class, int.class);
            Class<?> scStub = Class.forName("android.media.session.ISessionController$Stub");
            sessionControllerAsInterface = scStub.getMethod("asInterface", IBinder.class);
            Class<?> sc = Class.forName("android.media.session.ISessionController");
            sessionCallbackClass = Class.forName("android.media.session.ISessionControllerCallback");
            getPackageName = sc.getMethod("getPackageName");
            getTag = sc.getMethod("getTag");
            sessionControllerClass = sc;
            getService = Class.forName("android.os.ServiceManager")
                    .getMethod("getService", String.class);
        }
        IBinder binder = (IBinder) getService.invoke(null, "media_session");
        if (binder == null) return err("media_session service unavailable");
        Object sm = sessionManagerAsInterface.invoke(null, binder);
        List<?> sessions = (List<?>) getSessions.invoke(sm, null, 0);
        if (sessions == null) return err("no active bluetooth media session");
        Object target = null;
        for (Object item : sessions) {
            Object ctrl = (item instanceof IBinder)
                    ? sessionControllerAsInterface.invoke(null, (IBinder) item)
                    : item;
            if (ctrl == null) continue;
            if ("com.android.bluetooth".equals(getPackageName.invoke(ctrl))
                    || "A2dpMediaBrowserService".equals(getTag.invoke(ctrl))) {
                target = ctrl;
                break;
            }
        }
        if (target == null) return err("no active bluetooth media session");
        for (Method m : sessionControllerClass.getMethods()) {
            if (!m.getName().equals(action)) continue;
            Class<?>[] pt = m.getParameterTypes();
            if (pt.length == 0) {
                m.invoke(target);
                return "{\"ok\":true}";
            }
            if (pt.length == 1 && pt[0] == String.class) {
                m.invoke(target, "com.android.shell");
                return "{\"ok\":true}";
            }
            if (pt.length == 2 && pt[0] == String.class && pt[1] == sessionCallbackClass) {
                m.invoke(target, "com.android.shell", null);
                return "{\"ok\":true}";
            }
        }
        return err("no transport method: " + action);
    }

    static String off() throws Exception {
        boolean ok = (Boolean) setScanMode1.invoke(adapter, BluetoothAdapter.SCAN_MODE_NONE);
        int dropped = 0;
        StringBuilder failed = new StringBuilder();
        for (BluetoothDevice d : adapter.getBondedDevices()) {
            if (!(Boolean) isConnected.invoke(d)) continue;
            boolean done = false;
            try {
                done = disconnectDevice != null && (Boolean) disconnectDevice.invoke(d);
            } catch (Throwable t) {
                System.err.println("disconnectDevice " + d.getAddress() + ": " + t);
            }
            if (done) dropped++; else failed.append(' ').append(d.getAddress());
        }
        if (!ok) return err("setScanMode(NONE) refused");
        if (failed.length() > 0) return err("could not disconnect:" + failed);
        return "{\"ok\":true,\"disconnected\":" + dropped + "}";
    }

    static String list() throws Exception {
        StringBuilder sb = new StringBuilder("{\"ok\":true,\"devices\":[");
        Set<BluetoothDevice> bonded = adapter.getBondedDevices();
        boolean first = true;
        if (bonded != null) {
            for (BluetoothDevice d : bonded) {
                if (!first) sb.append(',');
                first = false;
                sb.append("{\"addr\":").append(q(d.getAddress()))
                        .append(",\"name\":").append(q(d.getName()))
                        .append(",\"connected\":").append((Boolean) isConnected.invoke(d)).append('}');
            }
        }
        sb.append("],\"scan\":").append(adapter.getScanMode())
                .append(",\"name\":").append(q(adapter.getName())).append('}');
        return sb.toString();
    }

    static BluetoothDevice device(String addr) {
        if (!BluetoothAdapter.checkBluetoothAddress(addr.toUpperCase())) return null;
        return adapter.getRemoteDevice(addr.toUpperCase());
    }

    static String result(boolean ok) {
        return ok ? "{\"ok\":true}" : err("call returned false");
    }

    static String err(String msg) {
        return "{\"ok\":false,\"error\":" + q(msg) + "}";
    }

    /** JSON string literal; null becomes "". Non-ASCII goes out as \\u escapes. */
    static String q(String s) {
        if (s == null) s = "";
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20 || c > 0x7e) sb.append(String.format("\\u%04x", (int) c));
                    else sb.append(c);
            }
        }
        return sb.append('"').toString();
    }

    /** Decodes the first audio track of in to a 16-bit PCM WAV at the source rate and channel count. */
    static void decode(String in, String out) throws Exception {
        MediaExtractor ex = new MediaExtractor();
        MediaCodec codec = null;
        try (RandomAccessFile raf = new RandomAccessFile(out, "rw")) {
            ex.setDataSource(in);
            MediaFormat fmt = null;
            for (int i = 0; i < ex.getTrackCount() && fmt == null; i++) {
                MediaFormat f = ex.getTrackFormat(i);
                if (f.getString(MediaFormat.KEY_MIME).startsWith("audio/")) {
                    ex.selectTrack(i);
                    fmt = f;
                }
            }
            if (fmt == null) throw new IllegalStateException("no audio track in " + in);
            int rate = fmt.getInteger(MediaFormat.KEY_SAMPLE_RATE);
            int ch = fmt.getInteger(MediaFormat.KEY_CHANNEL_COUNT);
            codec = MediaCodec.createDecoderByType(fmt.getString(MediaFormat.KEY_MIME));
            codec.configure(fmt, null, null, 0);
            codec.start();
            List<byte[]> packets = readPackets(ex, in);
            raf.setLength(0);
            raf.write(new byte[44]);
            long bytes = 0;
            int next = 0;
            boolean inDone = false, outDone = false;
            MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
            byte[] buf = new byte[0];
            long deadline = System.currentTimeMillis() + 30000;
            while (!outDone) {
                if (System.currentTimeMillis() > deadline) throw new IllegalStateException("decoder timed out");
                if (!inDone) {
                    int i = codec.dequeueInputBuffer(10000);
                    if (i >= 0) {
                        if (next == packets.size()) {
                            codec.queueInputBuffer(i, 0, 0, 0, MediaCodec.BUFFER_FLAG_END_OF_STREAM);
                            inDone = true;
                        } else {
                            byte[] pk = packets.get(next);
                            ByteBuffer ib = codec.getInputBuffer(i);
                            ib.clear();
                            ib.put(pk);
                            codec.queueInputBuffer(i, 0, pk.length, next * 20000L, 0);
                            next++;
                        }
                    }
                }
                int o = codec.dequeueOutputBuffer(info, 10000);
                if (o == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    MediaFormat of = codec.getOutputFormat();
                    rate = of.getInteger(MediaFormat.KEY_SAMPLE_RATE);
                    ch = of.getInteger(MediaFormat.KEY_CHANNEL_COUNT);
                } else if (o >= 0) {
                    if (info.size > 0) {
                        ByteBuffer ob = codec.getOutputBuffer(o);
                        ob.position(info.offset);
                        ob.limit(info.offset + info.size);
                        if (buf.length < info.size) buf = new byte[info.size];
                        ob.get(buf, 0, info.size);
                        raf.write(buf, 0, info.size);
                        bytes += info.size;
                    }
                    codec.releaseOutputBuffer(o, false);
                    if ((info.flags & MediaCodec.BUFFER_FLAG_END_OF_STREAM) != 0) outDone = true;
                }
            }
            if (bytes == 0) throw new IllegalStateException("decoder produced no audio");
            ByteBuffer h = ByteBuffer.allocate(44).order(ByteOrder.LITTLE_ENDIAN);
            h.put("RIFF".getBytes()).putInt((int) (36 + bytes)).put("WAVEfmt ".getBytes())
                    .putInt(16).putShort((short) 1).putShort((short) ch).putInt(rate)
                    .putInt(rate * ch * 2).putShort((short) (ch * 2)).putShort((short) 16)
                    .put("data".getBytes()).putInt((int) bytes);
            raf.seek(0);
            raf.write(h.array());
        } finally {
            if (codec != null) {
                try { codec.stop(); } catch (Throwable ignore) { }
                codec.release();
            }
            ex.release();
        }
    }

    /**
     * Compressed packets of the selected track. This build's MediaExtractor opens Ogg Opus
     * files but returns no samples from them, so fall back to unpacking the Ogg pages here.
     */
    static List<byte[]> readPackets(MediaExtractor ex, String path) throws Exception {
        List<byte[]> out = new ArrayList<>();
        ByteBuffer b = ByteBuffer.allocate(1 << 16);
        int n;
        while ((n = ex.readSampleData(b, 0)) >= 0) {
            byte[] pk = new byte[n];
            b.position(0);
            b.get(pk, 0, n);
            out.add(pk);
            ex.advance();
        }
        if (!out.isEmpty()) return out;
        byte[] f = java.nio.file.Files.readAllBytes(new File(path).toPath());
        java.io.ByteArrayOutputStream cur = new java.io.ByteArrayOutputStream();
        int pos = 0, packetNo = 0;
        while (pos + 27 <= f.length && f[pos] == 'O' && f[pos + 1] == 'g' && f[pos + 2] == 'g' && f[pos + 3] == 'S') {
            int segs = f[pos + 26] & 0xff;
            int data = pos + 27 + segs;
            for (int i = 0; i < segs; i++) {
                int len = f[pos + 27 + i] & 0xff;
                cur.write(f, data, len);
                data += len;
                if (len < 255) {
                    if (packetNo++ >= 2) out.add(cur.toByteArray()); // 0: OpusHead, 1: OpusTags
                    cur.reset();
                }
            }
            pos = data;
        }
        return out;
    }
}
