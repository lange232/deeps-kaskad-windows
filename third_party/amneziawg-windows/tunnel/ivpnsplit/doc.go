// Package ivpnsplit is a small client for the signed IVPN split-tunnel
// driver for Windows amd64.
//
// The driver exposes one device, \\.\IVPNSPLITTUNNEL. Commands are sent as
// DeviceIoControl function codes without CTL_CODE encoding. The driver keeps
// its own state, so a Session only owns the device handle; configuration is
// applied and removed through Apply and Stop.
//
// Application paths must be given in the form \??\C:\... because that is the
// form the Windows kernel reports for running processes. Apply accepts normal
// DOS paths (C:\...), Win32 long paths (\\?\C:\...) and already-native paths
// and converts them to that form.
package ivpnsplit
