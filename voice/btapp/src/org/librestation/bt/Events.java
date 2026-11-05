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
            int st = i.getIntExtra("android.bluetooth.profile.extra.STATE", 0);
            o.put("e", "a2dp");
            o.put("addr", d == null ? "" : d.getAddress());
            o.put("name", d == null || d.getName() == null ? "" : d.getName());
            o.put("state", st == 2 ? "connected" : "disconnected");
            break;
        }
        case A2DP_PLAY: {
            int st = i.getIntExtra("android.bluetooth.profile.extra.STATE", 11);
            o.put("e", "play");
            o.put("addr", d == null ? "" : d.getAddress());
            o.put("playing", st == 10);
            break;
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
                // Lines queued while disconnected are stale; the hello announces a fresh session.
                queue.clear();
                out.write("{\"e\":\"hello\"}\n".getBytes(StandardCharsets.UTF_8));
                out.flush();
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
