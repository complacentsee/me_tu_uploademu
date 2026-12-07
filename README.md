# PanelView ME backup simulator

A small Go emulator for testing automatic backups of a PanelView Plus 6 terminal. It implements the direct EtherNet/IP TCP requests used by [pymeu](https://github.com/aawilliams85/pymeu) for terminal identification, runtime file listing, and uploads. In ME terminology, an upload copies a file **from the terminal to the backup client**.

## Run the emulator

Requires Go 1.22 or later. The app uses the standard library.

```sh
go run .
```

This listens on `127.0.0.1:44818` and serves `Demo.mer`, a synthetic file for checking byte-for-byte transfers. To use real runtime files or your own fixtures, put them in a directory and run:

```sh
go run . -mer-dir ./fixtures
```

The simulator loads regular `.MER` files in that directory at startup, matches names case-insensitively, and preserves the original names in listings. Use ASCII filenames. Restart the simulator after adding, replacing, or removing fixtures to test how the next scheduled backup handles the change. An empty fixture directory simulates a terminal with no runtime files.

Files directly in the directory are on Internal Storage. Optional subdirectories add the external storages, using the paths the ME Transfer Utility expects on a PanelView Plus 6:

| Subdirectory | Storage | Terminal path |
| --- | --- | --- |
| *(top level)* | Internal Storage | `\Application Data\Rockwell Software\RSViewME\Runtime` |
| `external1` | External Storage 1 | `\Storage Card2\Rockwell Software\RSViewME\Runtime` |
| `external2` | External Storage 2 | `\USB Storage\Rockwell Software\RSViewME\Runtime` |

A missing subdirectory simulates a card or drive that is not inserted. Add `-trace` to log each registry read, helper call, upload request, and UDP discovery request.

## Discovery

The simulator answers ListIdentity and ListServices over UDP 44818 and over TCP, as a terminal does. FactoryTalk Linx point-to-point drivers and RSLinx Classic poll each configured address with a unicast ListIdentity and list a device only when it answers. Broadcast browsers find the simulator when they are on its subnet.

| Flag | Effect |
| --- | --- |
| `-udp=false` | Turn off UDP discovery. |
| `-advertise-ip ADDRESS` | Report `ADDRESS` in ListIdentity instead of the address the reply leaves from. Set a private address to simulate a device behind NAT. |

UDP binds all interfaces so broadcasts arrive. When `-listen` is a loopback address, UDP stays on loopback.

## Routing

The simulator accepts CIP Unconnected Send (Connection Manager, service `0x52`). A request whose route ends at the `-behind` address (default `192.168.1.20`) reaches the terminal, and the terminal's reply is returned unchanged, as a bridge does. A request routed to backplane slot 0 or `-module-slot` (default 3) is answered by a bridge module. Other slots are empty, and other addresses return "link address not available".

| Flag | Effect |
| --- | --- |
| `-bridge` | Present a 1756-EN2T/D to direct requests and discovery. The terminal is reachable only through the bridge. |
| `-behind ADDRESS` | Final route hop that reaches the terminal: an IP address on the bridge's port 2, or a slot number. |
| `-module-slot N` | Backplane slot of the module that leads to the terminal. |
| `-model NAME` | `panelview-plus-6` (default), or `panelview-5000`: a PanelView 5510 that identifies as an HMI (CIP device type 24) but has no FactoryTalk View ME runtime, so the ME Remote Services classes `0x4FD`, `0x4FE` and `0x4FF` answer "path destination unknown". |
| `-product-code N` | Report CIP product code `N` instead of the model's. |
| `-product-name NAME` | Report `NAME` (up to 32 characters) as the CIP product name instead of the model's. |
| `-revision MAJOR.MINOR` | Report this CIP revision instead of the model's, to simulate another firmware revision. |

The `panelview-5000` product code (`0x3D`) and revision (9.1) are placeholders. They have not been read from a real PanelView 5000. The three override flags let a backup client be tested against other models and firmware revisions without changing the simulator.

The bridge and the terminal answer the objects FactoryTalk Linx reads before routing: Identity, Port (`0xF4`, including the entry port) and TCP/IP Interface (`0xF5`). The TCP/IP address is the `-listen` address, or `-advertise-ip` when set, so FT Linx records a NAT private address when the two differ. A terminal reached through the bridge reports the `-behind` address.

With a route such as `Ethernet › 1756-EN2T/D › backplane slot 3 › port A › 192.168.1.20` configured in FT Linx, an FT Linx browse reaches the terminal through `[port 1, slot 3][port 2, 192.168.1.20]`.

If your backup client runs on a different machine or in a container, set `-listen` to a test-network address it can reach, keeping TCP port 44818 for standard pymeu clients.

## Try a backup with pymeu

With the simulator running in another terminal:

```sh
python -m pip install 'pymeu[pycomm3]'
python - <<'PY'
from pymeu import MEUtility
from pymeu.me.types import ResponseStatus

client = MEUtility(comms_path="127.0.0.1", driver="pycomm3")
result = client.upload_all("./backups", overwrite=True)
if result.status != ResponseStatus.SUCCESS:
    raise SystemExit(result.device.log)
PY
```

For a single runtime, call `client.upload("./backups/Demo.mer", overwrite=True)`. The `pylogix` driver works with the same direct address.

## Try a backup with the ME Transfer Utility stack

FactoryTalk View ME Transfer Utility components, reached through FactoryTalk Linx, also work with the simulator. Add the simulator's address to the FT Linx Ethernet driver on the client. FT Linx connects on TCP 44818, so the simulator needs that port on an address the client reaches, and no RSLinx or FT Linx can be running on the same host.

Two details matter to those components. Registry replies carry a value type (3 for DWORD, 8 for string), and `Results.txt` is UTF-16LE without a byte order mark, as RemoteHelper writes it on Windows CE. pymeu ignores the type and drops zero bytes, so it reads both.

The emulator covers read-only backup requests for one simulated model. Connected (class 3) messaging, downloads to the terminal, firmware updates, and runtime execution are outside its scope.
## PanelView 5000 runtime fixture

Use `pvemu -model panelview-5000 -pv5k-application runtime.vpdr` to preload a View Designer removable-media export. The simulator checks the ZIP directory for its project database and manifest, retains the exact bytes, and logs the SHA-256. This exercises local bundle ingestion. The View Designer network download handler still needs the provisioning protocol.

The PanelView 5000 model has experimental support for the provisioning path seen in View Designer 9.02's Large Forward Open. Connected explicit messages are delivered to the terminal dispatcher. In the first OEM Download trial, View Designer selected the routed simulator but failed its pre-download HMI property read before opening a provisioning connection. There is no saved network bundle from that trial.

Follow-up captures show that View Designer sends Get Attributes All to the Identity object and the simulator replies with CIP success and the configured 5510 identity. View Designer reports the same pre-download error with a directly browsed terminal, where the Identity request is unnested. Extending the reported product name to 32 bytes also left the error unchanged. The capture confirms delivery of the response on the wire. The OEM client's handling of the response still needs tracing, along with the provisioning exchange that follows a successful preflight.

A managed exception trace identified the preflight failure as a missing catalog capability for product code 1184, the 5510 firmware family's base code. Launching the simulator with `-product-code 1208 -revision 9.2` gives the View Designer 9.02 catalog entry for `2715P-B10CD` and let the matching project pass preflight. The Download then sent Large Forward Open to CIP class `0x0409`. The capture established a 40-byte open request header, including the two 32-bit network connection parameter fields. With the corrected parser, the simulator replied with CIP success to repeated opens. The client continued to retry without sending connected application messages, so the expected open reply and provisioning exchange still need validation.

A follow-up capture included both TCP and UDP. UDP carried EtherNet/IP identity discovery, and the client still did not send connected provisioning data. An experimental target connection ID with a startup-specific high word did not change that behavior. The managed exception trace identified the failed operation as the Rockwell Messaging Kernel's CIP session open. The client reported that it could not send `OPEN_SESSION` after the CIP connection failed. That places the remaining failure before the provisioning RPC and before any application bundle blocks.

The terminal firmware's Messaging Kernel supplies an ASCII decimal connection-pair ID in the Large Forward Open application reply. Adding that reply field advanced View Designer to connected EtherNet/IP traffic in the lab. The first connected frame used sequence 1 and carried an 80-byte Messaging Kernel heartbeat with the provisioning service address. It uses a leading framing byte and protobuf fields in place of the CIP explicit request format that the simulator currently expects. The emulator still needs to handle that heartbeat and the subsequent session messages before it can receive application blocks.

View Designer opens two Class 3 connections on separate TCP sockets. Its first open has transport byte `0x93` and a zero pair ID in the path data segment. The second uses transport byte `0x13` and carries the returned pair ID as a little-endian integer. The emulator now associates these connections and acknowledges the initial heartbeat with the empty connected reply seen in the terminal firmware handler. In the lab capture both opens succeeded and heartbeats continued, but no `OPEN_SESSION` or bundle blocks followed. The remaining step is to identify how the two connected channels transition from heartbeats to application messages.

After joining the pair, sending a target-initiated heartbeat on the reverse channel elicited the client's three-byte acknowledgement. An acknowledgement completes the exchange and requires no reply. With that handling in place, View Designer sent its first `OPEN_SESSION` to the provisioning service. The capture and terminal definitions identify it as Messaging Kernel protobuf message type 3, with the open-session body in field 25. The next reply is type 4 with its body in field 24. The network test stopped at session opening and did not transfer a bundle.

The OEM provisioning client calls `RequestDeploymentSession` with the filename and size. It passes a session ID, payload, and first and last flags to `TransferBlocks`, and checks each reply for success. The emulator's file receiver stages those blocks, verifies completion against the announced size, and publishes the exact bytes with a SHA-256. Receiver tests exercise completion and rejection of incomplete downloads. The network dispatcher still needs the provisioning decoder and session mapping before View Designer can use this receiver.

The OEM **Emulate Project** command provides a separate reference artifact. View Designer launched its runtime emulator with the path of a staged local `.vpd` as a process argument. The staged project was 809,123 bytes, with 62 ZIP members and SHA-256 `c4ec27c3cd181608f9b73321f79651d14240871bb9e7aa5bd667b72184e81f71`. It shared the edited source project's member names, with four members changed. The loopback startup capture showed runtime traffic, while the staged project was passed via the filesystem. This does not provide the network Download provisioning exchange.
