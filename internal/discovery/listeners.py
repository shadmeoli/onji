import re
import shutil
import socket
import subprocess

limit = int(sys.argv[1])
include, exclude = set(json.loads(sys.argv[2])), set(json.loads(sys.argv[3]))
result = {}


def wanted(port):
    return port not in exclude and (not include or port in include)


def add(address, port, pids):
    key = (address, port)
    record = {'address': address, 'port': port, 'pid': 0, 'name': '', 'identity': ''}
    for pid in pids:
        try:
            p = process_info(pid)
            record.update({k: p[k] for k in ('pid', 'name', 'identity')})
            break
        except (FileNotFoundError, ProcessLookupError, PermissionError):
            continue
    if key not in result or (not result[key]['pid'] and record['pid']):
        result[key] = record
    if len(result) > limit:
        fail('Service limit exceeded; narrow include_ports or increase max_services_per_host')


def from_ss():
    for family in ('4', '6'):
        child = subprocess.Popen(['ss', '-' + family, '-H', '-ltnp'], stdout=subprocess.PIPE,
                                 text=True, encoding='utf-8', errors='replace')
        try:
            for line in child.stdout:
                parts = line.split(None, 5)
                if len(parts) < 5:
                    fail('Unexpected ss output')
                address, port_text = parts[3].rsplit(':', 1)
                port = int(port_text)
                if not wanted(port):
                    continue
                address = address.strip('[]')
                if address == '*':
                    address = '0.0.0.0' if family == '4' else '::'
                pids = [int(m.group(1)) for m in re.finditer(r'pid=(\d+)', parts[5] if len(parts) > 5 else '')]
                add(address, port, pids)
            if child.wait() != 0:
                fail('ss failed')
        finally:
            child.stdout.close()
            if child.poll() is None:
                child.kill()
            child.wait()


def hex_address(text):
    raw = bytes.fromhex(text)
    if len(raw) == 4:
        return socket.inet_ntop(socket.AF_INET, raw[::-1])
    return socket.inet_ntop(socket.AF_INET6, b''.join(raw[i:i + 4][::-1] for i in range(0, 16, 4)))


def socket_owners(inodes):
    owners = {}
    for name in os.listdir('/proc'):
        if not name.isdigit():
            continue
        fd_dir = '/proc/' + name + '/fd'
        try:
            fds = os.listdir(fd_dir)
        except (FileNotFoundError, ProcessLookupError, PermissionError):
            continue
        for fd in fds:
            try:
                link = os.readlink(fd_dir + '/' + fd)
            except OSError:
                continue
            if link.startswith('socket:[') and link[8:-1] in inodes:
                owners.setdefault(link[8:-1], []).append(int(name))
    return owners


def from_proc():
    listening = []
    for path in ('/proc/net/tcp', '/proc/net/tcp6'):
        try:
            f = open(path)
        except FileNotFoundError:
            continue
        with f:
            next(f, None)
            for line in f:
                parts = line.split()
                if len(parts) < 10 or parts[3] != '0A':
                    continue
                address_hex, port_hex = parts[1].split(':')
                port = int(port_hex, 16)
                if wanted(port):
                    listening.append((hex_address(address_hex), port, parts[9]))
    owners = socket_owners({inode for _, _, inode in listening}) if listening else {}
    for address, port, inode in listening:
        add(address, port, sorted(owners.get(inode, [])))


if shutil.which('ss'):
    from_ss()
else:
    from_proc()
print(json.dumps(list(result.values())))
