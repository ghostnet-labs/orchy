// Package vm runs the VMs agents work in. A VM is a Tart clone of a golden
// image whose network blocks every address, the Mac included. The one thing it
// can reach is orchyd at 10.77.0.1: the far end of Softnet's WireGuard tunnel,
// which is a network stack inside this process and not an address on the Mac
// (PLAN: Isolation; design/spikes/03-runner-tunnel.md).
package vm

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

const (
	// Host is orchyd's address inside every VM.
	Host   = "10.77.0.1"
	guest  = "10.77.1.2"
	subnet = "10.77.0.0/24"
)

// VM is a running VM and the tunnel to it.
type VM struct {
	Name string

	net     *netstack.Net
	wg      *device.Device
	softnet *exec.Cmd
	control *os.File
	tart    *exec.Cmd
	gone    chan struct{} // closed when tart has exited
	once    sync.Once
}

// tool finds a program on PATH or in ~/.local/bin, where Tart and Softnet live.
func tool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".local", "bin", name)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%s isn't installed; rooms' VMs need it", name)
	}
	return p, nil
}

func tart(ctx context.Context, args ...string) ([]byte, error) {
	p, err := tool("tart")
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, p, args...).Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		return nil, fmt.Errorf("tart %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return out, err
}

type info struct {
	Running    bool
	MACAddress string
}

func get(ctx context.Context, name string) (info, error) {
	var i info
	out, err := tart(ctx, "get", name, "--format", "json")
	if err == nil {
		err = json.Unmarshal(out, &i)
	}
	return i, err
}

// Named lists the VMs whose name is one of these, or starts with it and a dot.
func Named(ctx context.Context, name string) (all, running []string, err error) {
	out, err := tart(ctx, "list", "--source", "local", "--format", "json")
	if err != nil {
		return nil, nil, err
	}
	var vms []struct {
		Name    string
		Running bool
	}
	if err := json.Unmarshal(out, &vms); err != nil {
		return nil, nil, err
	}
	for _, v := range vms {
		if v.Name == name || strings.HasPrefix(v.Name, name+".") {
			all = append(all, v.Name)
			if v.Running {
				running = append(running, v.Name)
			}
		}
	}
	return all, running, nil
}

// Halt stops a VM nobody holds any more, such as one left by an orchyd that
// was killed.
func Halt(ctx context.Context, name string) { tart(ctx, "stop", name, "--timeout", "5") }

// Reset deletes a VM; its next Start begins from a fresh clone.
func Reset(ctx context.Context, name string) error {
	if i, err := get(ctx, name); err != nil {
		return nil // there is none
	} else if i.Running {
		tart(ctx, "stop", name, "--timeout", "5")
	}
	_, err := tart(ctx, "delete", name)
	return err
}

// Rename gives a VM that isn't running another name.
func Rename(ctx context.Context, from, to string) error {
	_, err := tart(ctx, "rename", from, to)
	return err
}

// Stamp tells one build of an image from the next, by when its disk was written.
func Stamp(name string) string {
	home := os.Getenv("TART_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".tart")
	}
	f, err := os.Stat(filepath.Join(home, "vms", name, "disk.img"))
	if err != nil {
		return ""
	}
	return f.ModTime().UTC().Format(time.RFC3339)
}

// Start boots the VM called name, cloning it from golden if there is none yet.
// It returns once the VM is booting; nothing in it has answered yet.
func Start(ctx context.Context, name, golden string, logs io.Writer) (v *VM, err error) {
	i, err := get(ctx, name)
	if err != nil {
		if _, gerr := get(ctx, golden); gerr != nil {
			return nil, fmt.Errorf("there is no VM image %s yet; build it with images/build.sh", golden)
		}
		if _, err = tart(ctx, "clone", golden, name); err != nil {
			return nil, err
		}
		if i, err = get(ctx, name); err != nil {
			return nil, err
		}
	}
	if i.Running { // left over from an orchyd that was killed; its tunnel is gone
		tart(ctx, "stop", name, "--timeout", "5")
	}
	if _, err := tart(ctx, "set", name, "--cpu", strconv.Itoa(cores())); err != nil {
		return nil, err
	}

	v = &VM{Name: name, gone: make(chan struct{})}
	defer func() {
		if err != nil {
			v.Stop()
			v = nil
		}
	}()
	link, err := socketpair(syscall.SOCK_DGRAM) // the VM's Ethernet frames
	if err != nil {
		return v, err
	}
	defer closeAll(link[:]) // Softnet and Tart hold their own copies
	ctl, err := socketpair(syscall.SOCK_STREAM)
	if err != nil {
		return v, err
	}
	v.control = ctl[0]
	defer ctl[1].Close()

	path, err := tool("softnet")
	if err != nil {
		return v, err
	}
	v.softnet = exec.Command(path, "--control-fd", "3")
	v.softnet.ExtraFiles = []*os.File{ctl[1]}
	v.softnet.Stderr = logs
	if err = v.softnet.Start(); err != nil {
		v.softnet = nil
		return v, err
	}
	c := &rpc{f: v.control, r: bufio.NewReader(v.control)}
	if _, err = c.call("softnet.initialize", map[string]any{
		"vmNetType": "nat",
		"vms":       []any{map[string]any{"vmMacAddress": i.MACAddress, "allow": []string{}, "block": []string{"0.0.0.0/0"}}},
	}, link[1]); err != nil {
		return v, err
	}
	if err = v.tunnel(c); err != nil {
		return v, err
	}

	path, err = tool("tart")
	if err != nil {
		return v, err
	}
	v.tart = exec.Command(path, "run", "--no-graphics", "--net-fd=3", name)
	v.tart.ExtraFiles = []*os.File{link[0]}
	v.tart.Stdout, v.tart.Stderr = logs, logs
	if err = v.tart.Start(); err != nil {
		v.tart = nil
		return v, err
	}
	go func() { v.tart.Wait(); close(v.gone) }()
	// A refused start, such as Apple's limit of two macOS VMs, shows at once.
	select {
	case <-v.gone:
		return v, fmt.Errorf("the VM %s didn't start; a Mac runs at most two macOS VMs at once", name)
	case <-time.After(1500 * time.Millisecond):
	}
	return v, nil
}

// tunnel joins Softnet's WireGuard to a network stack inside this process.
func (v *VM) tunnel(c *rpc) error {
	dev, stack, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr(Host)}, nil, 1420)
	if err != nil {
		return err
	}
	v.net = stack
	v.wg = device.NewDevice(dev, &loopback{}, device.NewLogger(device.LogLevelSilent, ""))
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	first, err := c.call("softnet.wireguard.set", map[string]any{"address": guest, "routes": []string{subnet}, "peers": []any{}}, nil)
	if err != nil {
		return err
	}
	peer, err := base64.StdEncoding.DecodeString(first.PublicKey)
	if err != nil {
		return err
	}
	if err := v.wg.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=0\npublic_key=%s\nendpoint=127.0.0.1:%d\nallowed_ip=%s/32\n",
		hex.EncodeToString(key.Bytes()), hex.EncodeToString(peer), first.ListenPort, guest)); err != nil {
		return err
	}
	if err := v.wg.Up(); err != nil {
		return err
	}
	conf, err := v.wg.IpcGet()
	if err != nil {
		return err
	}
	port := 0
	for l := range strings.SplitSeq(conf, "\n") {
		if p, ok := strings.CutPrefix(l, "listen_port="); ok {
			fmt.Sscan(p, &port)
		}
	}
	if port == 0 {
		return errors.New("WireGuard has no port")
	}
	_, err = c.call("softnet.wireguard.set", map[string]any{"address": guest, "routes": []string{subnet}, "peers": []any{map[string]any{
		"publicKey": base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), "endpoint": fmt.Sprintf("127.0.0.1:%d", port), "allowedIPs": []string{subnet},
	}}}, nil)
	return err
}

// Listen opens a port on orchyd's address inside the VM. Nothing on the Mac
// or its network can reach it.
func (v *VM) Listen(port uint16) (net.Listener, error) {
	return v.net.ListenTCPAddrPort(netip.AddrPortFrom(netip.MustParseAddr(Host), port))
}

// ListenPacket is Listen for UDP.
func (v *VM) ListenPacket(port uint16) (net.PacketConn, error) {
	return v.net.ListenUDPAddrPort(netip.AddrPortFrom(netip.MustParseAddr(Host), port))
}

// Gone is closed when the VM has stopped.
func (v *VM) Gone() <-chan struct{} { return v.gone }

// Stop shuts the VM down and takes its network with it.
func (v *VM) Stop() {
	v.once.Do(func() {
		if v.tart != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			tart(ctx, "stop", v.Name, "--timeout", "10")
			select {
			case <-v.gone:
			case <-ctx.Done():
				v.tart.Process.Kill()
				<-v.gone
			}
		}
		if v.wg != nil {
			v.wg.Close()
		}
		if v.control != nil {
			v.control.Close() // Softnet leaves when its control socket closes
		}
		if v.softnet != nil {
			left := make(chan struct{})
			go func() { v.softnet.Wait(); close(left) }()
			select {
			case <-left:
			case <-time.After(5 * time.Second):
				v.softnet.Process.Signal(syscall.SIGTERM)
			}
		}
	})
}

// rpc is Softnet's line-by-line JSON-RPC over its control socket.
type rpc struct {
	f  *os.File
	r  *bufio.Reader
	id int
}

type wireguard struct {
	PublicKey  string `json:"publicKey"`
	ListenPort int    `json:"listenPort"`
}

// call sends one request. A file rides along as SCM_RIGHTS, as Softnet's
// initialize requires.
func (c *rpc) call(method string, params any, file *os.File) (wireguard, error) {
	var out struct {
		Result wireguard
		Error  *struct{ Message string }
	}
	c.id++
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return out.Result, err
	}
	line = append(line, '\n')
	if file != nil {
		err = syscall.Sendmsg(int(c.f.Fd()), line, syscall.UnixRights(int(file.Fd())), nil, 0)
	} else {
		_, err = c.f.Write(line)
	}
	if err != nil {
		return out.Result, fmt.Errorf("softnet: %w", err)
	}
	resp, err := c.r.ReadBytes('\n')
	if err != nil {
		return out.Result, fmt.Errorf("softnet ended during %s; see the room's VM log", method)
	}
	if err := json.Unmarshal(resp, &out); err != nil {
		return out.Result, fmt.Errorf("softnet: %w", err)
	}
	if out.Error != nil {
		return out.Result, fmt.Errorf("softnet refused %s: %s", method, out.Error.Message)
	}
	return out.Result, nil
}

func socketpair(typ int) (pair [2]*os.File, err error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, typ, 0)
	if err != nil {
		return pair, err
	}
	for i, fd := range fds {
		syscall.CloseOnExec(fd) // a child gets only what ExtraFiles gives it
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_SNDBUF, 1<<22)
		syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF, 1<<22)
		pair[i] = os.NewFile(uintptr(fd), "vm")
	}
	return pair, nil
}

func closeAll(fs []*os.File) {
	for _, f := range fs {
		f.Close()
	}
}
