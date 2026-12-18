// Spike 3 (throwaway): a stand-in for orchyd that starts Softnet and Tart
// itself, blocks all of the VM's traffic, and is reachable from the VM only
// through Softnet's WireGuard tunnel, which ends in this process's own
// user-space network stack at 10.77.0.1. Over the tunnel it serves a test
// page, the model proxy (holding the key) and orchy's room tools over MCP.
//
// Usage: spike3 <vm-name> <vm-mac> <worktree-dir> <log-dir>
package main

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

const (
	tunnelHost  = "10.77.0.1"
	tunnelGuest = "10.77.1.2"
	tunnelNet   = "10.77.0.0/24"
	wgPort      = 51820
)

type rpc struct {
	w   *os.File
	r   *bufio.Reader
	ctl int
	id  int
}

// call sends one JSON-RPC request; with fd >= 0 the fd rides along as
// SCM_RIGHTS on the request's bytes, as Softnet's initialize requires.
func (c *rpc) call(method string, params any, fd int) map[string]any {
	c.id++
	line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	line = append(line, '\n')
	if fd >= 0 {
		if err := syscall.Sendmsg(c.ctl, line, syscall.UnixRights(fd), nil, 0); err != nil {
			log.Fatalf("%s: sendmsg: %v", method, err)
		}
	} else if _, err := c.w.Write(line); err != nil {
		log.Fatalf("%s: write: %v", method, err)
	}
	resp, err := c.r.ReadBytes('\n')
	if err != nil {
		log.Fatalf("%s: read: %v", method, err)
	}
	var out map[string]any
	if err := json.Unmarshal(resp, &out); err != nil {
		log.Fatalf("%s: bad response %q", method, resp)
	}
	if e, ok := out["error"]; ok {
		log.Fatalf("%s: error %v", method, e)
	}
	log.Printf("softnet %s ok", method)
	return out["result"].(map[string]any)
}

func socketpair(typ int) [2]int {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, typ, 0)
	if err != nil {
		log.Fatal(err)
	}
	for _, fd := range fds {
		_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUF, 1<<22)
		_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1<<22)
	}
	return fds
}

func keychainKey() string {
	out, err := exec.Command("security", "find-generic-password", "-s", "orchy-anthropic", "-a", "orchy", "-w").Output()
	if err != nil {
		log.Fatal("no orchy-anthropic key in the Keychain")
	}
	return strings.TrimSpace(string(out))
}

func main() {
	if len(os.Args) != 5 {
		log.Fatal("usage: spike3 <vm-name> <vm-mac> <worktree-dir> <log-dir>")
	}
	vmName, vmMAC, worktree, logDir := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	home, _ := os.UserHomeDir()

	// 1. Softnet with a control socket, then initialise the VM with everything blocked.
	vm := socketpair(syscall.SOCK_DGRAM)
	ctl := socketpair(syscall.SOCK_STREAM)
	softnet := exec.Command(filepath.Join(home, ".local/bin/softnet"), "--control-fd", "3")
	softnet.ExtraFiles = []*os.File{os.NewFile(uintptr(ctl[1]), "softnet-control")}
	softnet.Stderr, _ = os.Create(filepath.Join(logDir, "softnet.log"))
	if err := softnet.Start(); err != nil {
		log.Fatal(err)
	}
	ctlFile := os.NewFile(uintptr(ctl[0]), "control")
	c := &rpc{w: ctlFile, r: bufio.NewReader(ctlFile), ctl: ctl[0]}
	c.call("softnet.initialize", map[string]any{
		"vmNetType": "nat",
		"vms":       []any{map[string]any{"vmMacAddress": vmMAC, "allow": []string{}, "block": []string{"0.0.0.0/0"}}},
	}, vm[1])

	// 2. WireGuard ending in this process's own network stack.
	tunDev, tnet, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(tunnelHost)}, nil, 1420)
	if err != nil {
		log.Fatal(err)
	}
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	first := c.call("softnet.wireguard.set", map[string]any{"address": tunnelGuest, "routes": []string{tunnelNet}, "peers": []any{}}, -1)
	softnetPub, _ := base64.StdEncoding.DecodeString(first["publicKey"].(string))
	softnetPort := int(first["listenPort"].(float64))
	wg := device.NewDevice(tunDev, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "wg: "))
	if err := wg.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nendpoint=127.0.0.1:%d\nallowed_ip=%s/32\n",
		hex.EncodeToString(priv.Bytes()), wgPort, hex.EncodeToString(softnetPub), softnetPort, tunnelGuest)); err != nil {
		log.Fatal(err)
	}
	if err := wg.Up(); err != nil {
		log.Fatal(err)
	}
	c.call("softnet.wireguard.set", map[string]any{
		"address": tunnelGuest, "routes": []string{tunnelNet},
		"peers": []any{map[string]any{
			"publicKey":  base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
			"endpoint":   fmt.Sprintf("127.0.0.1:%d", wgPort),
			"allowedIPs": []string{tunnelNet},
		}},
	}, -1)
	log.Printf("tunnel: orchyd is %s inside the VM; softnet's WireGuard port %d", tunnelHost, softnetPort)

	// 3. Services on the tunnel address only.
	serve := func(port int, h http.Handler) {
		l, err := tnet.ListenTCPAddrPort(netip.AddrPortFrom(netip.MustParseAddr(tunnelHost), uint16(port)))
		if err != nil {
			log.Fatal(err)
		}
		go func() { log.Println(http.Serve(l, h)) }()
	}
	serve(80, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "orchyd stand-in, reached through the WireGuard tunnel")
	}))

	key := keychainKey()
	upstream, _ := url.Parse("https://api.anthropic.com")
	proxyLog, _ := os.Create(filepath.Join(logDir, "model-proxy.log"))
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Header.Del("Authorization")
			r.Out.Header.Set("x-api-key", key)
			fmt.Fprintf(proxyLog, "%s %s %s session=%s\n", time.Now().Format(time.TimeOnly), r.In.Method, r.In.URL.Path, r.In.Header.Get("X-Claude-Code-Session-Id"))
		},
		FlushInterval: -1,
	}
	serve(8080, proxy)

	type status struct {
		Done    string `json:"done"`
		Doing   string `json:"doing"`
		Next    string `json:"next"`
		OnTrack bool   `json:"on_track"`
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "orchy", Version: "0.0.1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "post_status", Description: "Post a status update to the room in the fixed shape."},
		func(_ context.Context, _ *mcp.CallToolRequest, in status) (*mcp.CallToolResult, any, error) {
			log.Printf("ROOM TOOL post_status over the tunnel: %+v", in)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Status posted to the room."}}}, nil, nil
		})
	serve(9000, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))

	// 4. Tart, with its network on the socket Softnet now controls.
	tart := exec.Command("tart", "run", "--no-graphics", "--net-fd=3", "--dir=work:"+worktree, vmName)
	tart.ExtraFiles = []*os.File{os.NewFile(uintptr(vm[0]), "vm-net")}
	tart.Stdout, _ = os.Create(filepath.Join(logDir, "tart.log"))
	tart.Stderr = tart.Stdout
	if err := tart.Start(); err != nil {
		log.Fatal(err)
	}
	log.Printf("READY: VM %s started", vmName)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- tart.Wait() }()
	select {
	case <-sig:
		_ = exec.Command("tart", "stop", vmName).Run()
		<-done
	case err := <-done:
		log.Printf("tart exited: %v", err)
	}
	wg.Close()
	_ = softnet.Wait()
	log.Println("stopped")
}
