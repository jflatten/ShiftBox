//go:build darwin && cgo

#include <sys/types.h>
#include <sys/socket.h>
#include <sys/socketvar.h>
#include <sys/sysctl.h>
#include <netinet/in.h>
#include <netinet/in_pcb.h>
#include <netinet/tcp.h>
#include <netinet/tcp_fsm.h>
#include <netinet/tcp_timer.h>
#include <netinet/tcp_var.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// The bounded kernel TCP snapshot holds both the browser's connecting socket
// and our accepted socket. Select the browser port as the local end of the tuple.
int shiftbox_browser_socket_owned(uint16_t client, uint16_t server, uint32_t uid) {
    const char *name = "net.inet.tcp.pcblist64";
    size_t size = 0;
    if (sysctlbyname(name, NULL, &size, NULL, 0) != 0 || size > 32*1024*1024) return 0;
    size += sizeof(struct xtcpcb64) * 16;
    char *data = malloc(size);
    if (!data) return 0;
    int matched = 0;
    if (sysctlbyname(name, data, &size, NULL, 0) == 0) {
        for (size_t off = 0; size-off >= sizeof(uint32_t); ) {
            uint32_t len;
            memcpy(&len, data+off, sizeof(len));
            if (len < sizeof(len) || len > size-off) break;
            if (len == sizeof(struct xtcpcb64)) {
                const struct xtcpcb64 *tcp = (const void *)(data+off);
                const struct xinpcb64 *ip = &tcp->xt_inpcb;
                if (tcp->t_state == TCPS_ESTABLISHED && (ip->inp_vflag & INP_IPV4) &&
                    ip->inp_lport == htons(client) && ip->inp_fport == htons(server) &&
                    ip->inp_laddr.s_addr == htonl(INADDR_LOOPBACK) &&
                    ip->inp_faddr.s_addr == htonl(INADDR_LOOPBACK) &&
                    ip->xi_socket.so_uid == uid) {
                    matched = 1;
                    break;
                }
            }
            off += len;
        }
    }
    free(data);
    return matched;
}
