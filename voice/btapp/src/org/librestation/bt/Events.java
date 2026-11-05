package org.librestation.bt;

import android.app.Service;
import android.bluetooth.BluetoothDevice;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.os.IBinder;
import android.util.Log;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.LinkedBlockingQueue;
import org.json.JSONObject;

/**
 * Forwards Bluetooth sink events to voiced as JSON lines over TCP 127.0.0.1:8782.
 * A root app_process cannot receive broadcasts, so this ordinary app does it.
 */
public class Events extends Service {
    private static final String TAG = "librestation-bt";
    private static final String A2DP_CONN = "android.bluetooth.a2dp-sink.profile.action.CONNECTION_STATE_CHANGED";
    private static final String A2DP_PLAY = "android.bluetooth.a2dp-sink.profile.action.PLAYING_STATE_CHANGED";
    private static final String VOLUME = "android.bluetooth.avrcp-controller.profile.action.VOLUME_EVENT";
    private static final String VOLUME_EXTRA = "android.bluetooth.avrcp-controller.profile.extra.VOLUME";
    private static final int QUEUE_MAX = 64;
    private static final int PORT = 8782;

    // Queue is bounded: while voiced is away the oldest lines are dropped.
    private final LinkedBlockingQueue<String> queue = new LinkedBlockingQueue<>(QUEUE_MAX);
    private volatile boolean running;
    private Thread writer;

    private final BroadcastReceiver receiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context c, Intent i) {
            try {
                handle(i);
            } catch (Exception e) {
                Log.w(TAG, "event: " + e);
            }
        }
    };

    private void handle(Intent i) throws Exception {
        String a = i.getAction();
        if (a == null) return;
        JSONObject o = new JSONObject();
        BluetoothDevice d = i.getParcelableExtra(BluetoothDevice.EXTRA_DEVICE);
        switch (a) {
        case A2DP_CONN: {
            int st = i.getIntExtra("android.bluetooth.profile.extra.STATE", -1);
            // CONNECTING (1) and DISCONNECTING (3) are transitions, not states
            if (st != 2 && st != 0) return;
            String addr = d == null ? "" : d.getAddress();
            String name = d == null || d.getName() == null ? "" : d.getName();
            synchronized (lock) {
                if (st == 2) {
                    connected.put(addr, name);
                } else {
                    connected.remove(addr);
                    playing.remove(addr);
                }
                enqueue(a2dpLine(addr, name, st == 2));
            }
            return;
        }
        case A2DP_PLAY: {
            int st = i.getIntExtra("android.bluetooth.profile.extra.STATE", 11);
            o.put("e", "play");
            o.put("addr", d == null ? "" : d.getAddress());
            o.put("playing", st == 10);
            synchronized (lock) {
                playing.put(d == null ? "" : d.getAddress(), st == 10);
                enqueue(o.toString());
            }
            return;
        }
        case VOLUME:
            o.put("e", "volume");
            o.put("v", i.getIntExtra(VOLUME_EXTRA, -1));
            break;
        case BluetoothDevice.ACTION_PAIRING_REQUEST:
            o.put("e", "pair");
            o.put("addr", d == null ? "" : d.getAddress());
            o.put("variant", i.getIntExtra(BluetoothDevice.EXTRA_PAIRING_VARIANT, -1));
            break;
        default:
            return;
        }
        enqueue(o.toString());
    }

    // Last known state per address, replayed after every (re)connect to voiced.
    private final Object lock = new Object();
    private final java.util.Map<String, String> connected = new java.util.LinkedHashMap<>();
    private final java.util.Map<String, Boolean> playing = new java.util.HashMap<>();

    private static String a2dpLine(String addr, String name, boolean up) throws Exception {
        JSONObject o = new JSONObject();
        o.put("e", "a2dp");
        o.put("addr", addr);
        o.put("name", name);
        o.put("state", up ? "connected" : "disconnected");
        return o.toString();
    }

    // Replaces whatever piled up while voiced was away with the current picture.
    private void snapshot() throws Exception {
        synchronized (lock) {
            queue.clear();
            for (java.util.Map.Entry<String, String> e : connected.entrySet()) {
                enqueue(a2dpLine(e.getKey(), e.getValue(), true));
                JSONObject p = new JSONObject();
                p.put("e", "play");
                p.put("addr", e.getKey());
                Boolean pl = playing.get(e.getKey());
                p.put("playing", pl != null && pl);
                enqueue(p.toString());
            }
        }
    }

    private void enqueue(String line) {
        while (!queue.offer(line)) queue.poll();
    }

    @Override
    public void onCreate() {
        super.onCreate();
        IntentFilter f = new IntentFilter();
        f.addAction(A2DP_CONN);
        f.addAction(A2DP_PLAY);
        f.addAction(VOLUME);
        f.addAction(BluetoothDevice.ACTION_PAIRING_REQUEST);
        f.setPriority(IntentFilter.SYSTEM_LOW_PRIORITY);
        registerReceiver(receiver, f);
        running = true;
        writer = new Thread(new Runnable() {
            @Override
            public void run() {
                writeLoop();
            }
        }, "bt-writer");
        writer.setDaemon(true);
        writer.start();
        Log.i(TAG, "started");
    }

    private void writeLoop() {
        while (running) {
            try (final Socket s = new Socket()) {
                s.connect(new InetSocketAddress("127.0.0.1", PORT), 2000);
                s.setTcpNoDelay(true);
                OutputStream out = s.getOutputStream();
                out.write("{\"e\":\"hello\"}\n".getBytes(StandardCharsets.UTF_8));
                out.flush();
                snapshot();
                Log.i(TAG, "connected");
                // voiced never sends; a read returning means it went away. Close so the loop notices.
                Thread watch = new Thread(new Runnable() {
                    @Override
                    public void run() {
                        try {
                            while (s.getInputStream().read() >= 0) { }
                        } catch (Exception e) {
                        }
                        try {
                            s.close();
                        } catch (Exception e) {
                        }
                    }
                }, "bt-watch");
                watch.setDaemon(true);
                watch.start();
                while (running && !s.isClosed()) {
                    String line = queue.poll(5, java.util.concurrent.TimeUnit.SECONDS);
                    if (line == null) continue;
                    try {
                        out.write((line + "\n").getBytes(StandardCharsets.UTF_8));
                        out.flush();
                    } catch (Exception e) {
                        queue.offer(line);
                        throw e;
                    }
                }
            } catch (InterruptedException e) {
                return;
            } catch (Exception e) {
                // voiced not listening yet, or it went away: retry below
            }
            try {
                Thread.sleep(2000);
            } catch (InterruptedException e) {
                return;
            }
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        return START_STICKY;
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public void onDestroy() {
        running = false;
        unregisterReceiver(receiver);
        if (writer != null) writer.interrupt();
        super.onDestroy();
    }
}
