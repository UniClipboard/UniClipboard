package app.uniclipboard.engine;

import androidx.annotation.RequiresApi;
import android.content.Context;
import android.content.pm.PackageManager;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.wifi.WifiManager;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.os.Build;
import java.net.InetAddress;
import java.util.Arrays;
import java.util.HashMap;
import java.util.concurrent.Executor;
import mobile.LANBrowser;
import mobile.LANBrowseOperation;
import mobile.LANBrowseSink;

/** Passive factory. Only an explicitly permitted discovery run starts NSD. */
final class LANBrowserHost implements LANBrowser {
  private final Context app;

  LANBrowserHost(Context app) {
    this.app = app.getApplicationContext();
  }

  @Override
  public LANBrowseOperation browse(String iface, LANBrowseSink sink) {
    if (Build.VERSION.SDK_INT < 34 || iface == null || sink == null) return null;
    if (Build.VERSION.SDK_INT >= 37 &&
        app.checkSelfPermission("android.permission.ACCESS_LOCAL_NETWORK") != PackageManager.PERMISSION_GRANTED) {
      return null;
    }
    try {
      ConnectivityManager cm = app.getSystemService(ConnectivityManager.class);
      // The default network can be a VPN or cellular. Match the exact LAN
      // link selected from the Engine host's LinkProperties snapshot.
      for (Network network : cm.getAllNetworks()) {
        LinkProperties link = cm.getLinkProperties(network);
        if (link == null || !iface.equals(link.getInterfaceName())) continue;
        NetworkCapabilities caps = cm.getNetworkCapabilities(network);
        if (caps == null || caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) continue;
        boolean wifi = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        if (!wifi && !caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) continue;
        Run run = new Run(app, network, sink, wifi);
        run.start();
        return run;
      }
      return null;
    } catch (RuntimeException unavailable) {
      return null;
    }
  }

  @RequiresApi(34)
  private static final class Run implements NsdManager.DiscoveryListener, LANBrowseOperation {
    final NsdManager nsd;
    final Executor queue;
    final WifiManager.MulticastLock multicast;
    final Network network;
    final LANBrowseSink sink;
    final HashMap<String, Info> services = new HashMap<>();
    boolean stopped;

    Run(Context app, Network network, LANBrowseSink sink, boolean wifi) {
      multicast = wifi ? app.getSystemService(WifiManager.class).createMulticastLock("uniclipboard-nearby") : null;
      nsd = app.getSystemService(NsdManager.class);
      queue = app.getMainExecutor();
      this.network = network;
      this.sink = sink;
    }

    void start() {
      // The Go responder also needs multicast while background sync is off.
      if (multicast != null) multicast.acquire();
      try {
        nsd.discoverServices("_uniclip._tcp", NsdManager.PROTOCOL_DNS_SD, network, queue, this);
      } catch (RuntimeException error) {
        if (multicast != null) multicast.release();
        throw error;
      }
    }

    @Override public void stop() {
      queue.execute(() -> {
        if (stopped) return;
        stopped = true;
        if (multicast != null) multicast.release();
        for (Info info : services.values()) info.close();
        services.clear();
        try { nsd.stopServiceDiscovery(this); } catch (RuntimeException ignored) { }
      });
    }

    @Override public void onDiscoveryStarted(String type) { }
    @Override public void onDiscoveryStopped(String type) { sink.unavailable(); }
    @Override public void onStartDiscoveryFailed(String type, int error) { sink.unavailable(); }
    @Override public void onStopDiscoveryFailed(String type, int error) { sink.unavailable(); }

    @Override public void onServiceFound(NsdServiceInfo service) {
      String id = service.getServiceName();
      if (stopped || services.size() >= 64 || !id.matches("[a-f0-9]{32}") ||
          services.containsKey(id) || !network.equals(service.getNetwork())) return;
      Info info = new Info(id);
      services.put(id, info);
      try {
        nsd.registerServiceInfoCallback(service, queue, info);
      } catch (RuntimeException unavailable) {
        services.remove(id);
        sink.unavailable();
      }
    }

    @Override public void onServiceLost(NsdServiceInfo service) {
      Info info = services.get(service.getServiceName());
      if (info != null) info.onServiceLost();
    }

    private final class Info implements NsdManager.ServiceInfoCallback {
      final String id;
      Info(String id) { this.id = id; }

      @Override public void onServiceInfoCallbackRegistrationFailed(int code) {
        if (services.remove(id, this)) sink.lost(id);
      }
      @Override public void onServiceInfoCallbackUnregistered() {
        if (services.remove(id, this)) sink.lost(id);
      }
      @Override public void onServiceLost() {
        if (services.remove(id, this)) {
          sink.lost(id);
          close();
        }
      }

      @Override public void onServiceUpdated(NsdServiceInfo service) {
        if (stopped || services.get(id) != this) return;
        byte[] v = service.getAttributes().get("v");
        byte[] p = service.getAttributes().get("p");
        if (network.equals(service.getNetwork()) && id.equals(service.getServiceName()) &&
            Arrays.equals(v, new byte[]{'1'}) && service.getPort() > 0) {
          for (InetAddress address : service.getHostAddresses()) {
            if (address instanceof java.net.Inet4Address && !address.isLoopbackAddress() && !address.isLinkLocalAddress()) {
              sink.found(id, address.getHostAddress(), service.getPort(), Arrays.equals(p, new byte[]{'1'}), 120);
              return;
            }
          }
        }
        sink.lost(id);
      }

      void close() {
        try { nsd.unregisterServiceInfoCallback(this); } catch (RuntimeException ignored) { }
      }
    }
  }
}
