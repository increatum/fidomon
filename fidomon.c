// fidomon — статусное табло FidoNet-узла на SparkFun OLED Block (Intel Edison)
// Экран 64x48, fbtft/ssd1306, 16bpp RGB565. Ввод: джойстик gpio-keys.
// Сборка: gcc -O2 -static -o fidomon fidomon.c

#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <unistd.h>
#include <fcntl.h>
#include <errno.h>
#include <time.h>
#include <poll.h>
#include <dirent.h>
#include <signal.h>
#include <sys/mman.h>
#include <sys/ioctl.h>
#include <sys/statvfs.h>
#include <sys/stat.h>
#include <sys/wait.h>
#include <grp.h>
#include <linux/fb.h>
#include <linux/input.h>

#define W 64
#define H 48
#define COLS 10
#define ROWS 6

// Реальные коды кнопок джойстика (gpio-keys), НЕ стандартные KEY_ENTER/A/B из
// <linux/input.h> (28/30/48) - те никогда не совпадут с тем, что шлёт плата.
// Подтверждено чтением битовой маски KEY= в /proc/bus/input/devices.
#define BTN_UP     103
#define BTN_DOWN   108
#define BTN_LEFT   105
#define BTN_RIGHT  106
#define BTN_CENTER 288
#define BTN_A      104
#define BTN_B      109

static const uint8_t font5x7[96][5] = {
{0x00,0x00,0x00,0x00,0x00},{0x00,0x00,0x5F,0x00,0x00},{0x00,0x07,0x00,0x07,0x00},
{0x14,0x7F,0x14,0x7F,0x14},{0x24,0x2A,0x7F,0x2A,0x12},{0x23,0x13,0x08,0x64,0x62},
{0x36,0x49,0x55,0x22,0x50},{0x00,0x05,0x03,0x00,0x00},{0x00,0x1C,0x22,0x41,0x00},
{0x00,0x41,0x22,0x1C,0x00},{0x14,0x08,0x3E,0x08,0x14},{0x08,0x08,0x3E,0x08,0x08},
{0x00,0x50,0x30,0x00,0x00},{0x08,0x08,0x08,0x08,0x08},{0x00,0x60,0x60,0x00,0x00},
{0x20,0x10,0x08,0x04,0x02},{0x3E,0x51,0x49,0x45,0x3E},{0x00,0x42,0x7F,0x40,0x00},
{0x42,0x61,0x51,0x49,0x46},{0x21,0x41,0x45,0x4B,0x31},{0x18,0x14,0x12,0x7F,0x10},
{0x27,0x45,0x45,0x45,0x39},{0x3C,0x4A,0x49,0x49,0x30},{0x01,0x71,0x09,0x05,0x03},
{0x36,0x49,0x49,0x49,0x36},{0x06,0x49,0x49,0x29,0x1E},{0x00,0x36,0x36,0x00,0x00},
{0x00,0x56,0x36,0x00,0x00},{0x08,0x14,0x22,0x41,0x00},{0x14,0x14,0x14,0x14,0x14},
{0x00,0x41,0x22,0x14,0x08},{0x02,0x01,0x51,0x09,0x06},{0x32,0x49,0x79,0x41,0x3E},
{0x7E,0x11,0x11,0x11,0x7E},{0x7F,0x49,0x49,0x49,0x36},{0x3E,0x41,0x41,0x41,0x22},
{0x7F,0x41,0x41,0x22,0x1C},{0x7F,0x49,0x49,0x49,0x41},{0x7F,0x09,0x09,0x09,0x01},
{0x3E,0x41,0x49,0x49,0x7A},{0x7F,0x08,0x08,0x08,0x7F},{0x00,0x41,0x7F,0x41,0x00},
{0x20,0x40,0x41,0x3F,0x01},{0x7F,0x08,0x14,0x22,0x41},{0x7F,0x40,0x40,0x40,0x40},
{0x7F,0x02,0x0C,0x02,0x7F},{0x7F,0x04,0x08,0x10,0x7F},{0x3E,0x41,0x41,0x41,0x3E},
{0x7F,0x09,0x09,0x09,0x06},{0x3E,0x41,0x51,0x21,0x5E},{0x7F,0x09,0x19,0x29,0x46},
{0x46,0x49,0x49,0x49,0x31},{0x01,0x01,0x7F,0x01,0x01},{0x3F,0x40,0x40,0x40,0x3F},
{0x1F,0x20,0x40,0x20,0x1F},{0x3F,0x40,0x38,0x40,0x3F},{0x63,0x14,0x08,0x14,0x63},
{0x07,0x08,0x70,0x08,0x07},{0x61,0x51,0x49,0x45,0x43},{0x00,0x7F,0x41,0x41,0x00},
{0x02,0x04,0x08,0x10,0x20},{0x00,0x41,0x41,0x7F,0x00},{0x04,0x02,0x01,0x02,0x04},
{0x40,0x40,0x40,0x40,0x40},{0x00,0x01,0x02,0x04,0x00},{0x20,0x54,0x54,0x54,0x78},
{0x7F,0x48,0x44,0x44,0x38},{0x38,0x44,0x44,0x44,0x20},{0x38,0x44,0x44,0x48,0x7F},
{0x38,0x54,0x54,0x54,0x18},{0x08,0x7E,0x09,0x01,0x02},{0x0C,0x52,0x52,0x52,0x3E},
{0x7F,0x08,0x04,0x04,0x78},{0x00,0x44,0x7D,0x40,0x00},{0x20,0x40,0x44,0x3D,0x00},
{0x7F,0x10,0x28,0x44,0x00},{0x00,0x41,0x7F,0x40,0x00},{0x7C,0x04,0x18,0x04,0x78},
{0x7C,0x08,0x04,0x04,0x78},{0x38,0x44,0x44,0x44,0x38},{0x7C,0x14,0x14,0x14,0x08},
{0x08,0x14,0x14,0x18,0x7C},{0x7C,0x08,0x04,0x04,0x08},{0x48,0x54,0x54,0x54,0x20},
{0x04,0x3F,0x44,0x40,0x20},{0x3C,0x40,0x40,0x20,0x7C},{0x1C,0x20,0x40,0x20,0x1C},
{0x3C,0x40,0x30,0x40,0x3C},{0x44,0x28,0x10,0x28,0x44},{0x0C,0x50,0x50,0x50,0x3C},
{0x44,0x64,0x54,0x4C,0x44},{0x00,0x08,0x36,0x41,0x00},{0x00,0x00,0x7F,0x00,0x00},
{0x00,0x41,0x36,0x08,0x00},{0x08,0x08,0x2A,0x1C,0x08},{0x00,0x00,0x00,0x00,0x00},
};

static uint8_t canvas[H][W];           // 0/1
static uint16_t *fbmem; static int fbfd = -1; static long fblen;
static int test_mode = 0;
static int start_screen = 0;                 // -s N: стартовый экран (для теста)
static long g_tick = 0;                // секунды с запуска, для часов/скринсейвера
static long now_ms(void) {
	struct timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts);
	return (long)ts.tv_sec * 1000 + ts.tv_nsec / 1000000;
}

static void cls(void) { memset(canvas, 0, sizeof canvas); }
static void px(int x, int y, int on) {
	if (x < 0 || y < 0 || x >= W || y >= H) return;
	canvas[y][x] = on ? 1 : 0;
}
static void glyph(int x, int y, char c, int inv) {
	if ((unsigned char)c < 32 || (unsigned char)c > 127) c = '?';
	const uint8_t *g = font5x7[(unsigned char)c - 32];
	for (int col = 0; col < 6; col++) {
		uint8_t bits = col < 5 ? g[col] : 0;
		for (int row = 0; row < 8; row++) {
			int on = (bits >> row) & 1;
			px(x + col, y + row, inv ? !on : on);
		}
	}
}
static void text(int cx, int cy, const char *s, int inv) {
	for (int i = 0; s[i] && cx + i < COLS; i++)
		glyph((cx + i) * 6, cy * 8, s[i], inv);
}
static void bar(int cy, int pct) {            // горизонтальная шкала
	int y = cy * 8 + 2, w = (pct * (W - 4)) / 100;
	for (int x = 0; x < W - 4; x++) { px(2 + x, y, x < w); px(2 + x, y + 3, x < w); }
	for (int yy = y; yy <= y + 3; yy++) { px(1, yy, 1); px(W - 2, yy, 1); }
}
static int triangle_wave(long t, int max_val, int period) {  // 0..max_val..0..max_val...
	if (max_val <= 0 || period <= 0) return 0;
	long m = t % (2L * period);
	if (m > period) m = 2L * period - m;
	return (int)((long)max_val * m / period);
}
static void text_marquee(int cx, int cy, int width, const char *s, int inv) {
	// если влезает целиком - просто выводим и дополняем пробелами;
	// если нет - плавная посимвольная бегущая строка (пиксельный сдвиг внутри глифа)
	int len = (int)strlen(s);
	if (len <= width) {
		char buf[32];
		snprintf(buf, sizeof buf, "%-*.*s", width, width, s);
		text(cx, cy, buf, inv);
		return;
	}
	char padded[80];
	snprintf(padded, sizeof padded, "%s   ", s);   // зазор между повторами
	int plen = (int)strlen(padded);
	if (plen < 1) plen = 1;
	// скорость: ~12 пикселей в секунду - заметно быстрее, и рендер по
	// миллисекундам (не по целым секундам) даёт настоящую плавность
	long pix = (now_ms() * 12 / 1000) % (plen * 6);
	int charoff = (int)(pix / 6);
	int pxoff = (int)(pix % 6);
	for (int i = 0; i < width + 1 && (cx + i) < COLS; i++) {
		char c = padded[(charoff + i) % plen];
		if ((unsigned char)c < 32 || (unsigned char)c > 127) c = '?';
		const uint8_t *g = font5x7[(unsigned char)c - 32];
		int x0 = (cx + i) * 6 - pxoff, y0 = cy * 8;
		for (int col = 0; col < 6; col++) {
			uint8_t bits = (col < 5 ? g[col] : 0);
			for (int row = 0; row < 8; row++) {
				int on = (bits >> row) & 1;
				px(x0 + col, y0 + row, inv ? !on : on);
			}
		}
	}
}

static void fb_flush(int xoff, int yoff) {
	if (test_mode) {
		printf("\x1b[H\x1b[2J+"); for (int x=0;x<W;x++) putchar('-'); printf("+\n");
		for (int y = 0; y < H; y++) { putchar('|');
			for (int x = 0; x < W; x++) putchar(canvas[y][x] ? '#' : ' ');
			printf("|\n"); }
		putchar('+'); for (int x=0;x<W;x++) putchar('-'); printf("+\n");
		fflush(stdout); return;
	}
	if (!fbmem) return;
	for (int y = 0; y < H; y++)
		for (int x = 0; x < W; x++) {
			int sy = y - yoff, sx = x - xoff;
			int on = (sy >= 0 && sy < H && sx >= 0 && sx < W) ? canvas[sy][sx] : 0;
			fbmem[y * (128 / 2) + x] = on ? 0xFFFF : 0x0000;
		}
}

/* ---------- сбор данных ---------- */

static char nodeaddr[32] = "2:5030/165";
static char uplink_addr[32] = "2:5030/0";
static char binkd_cfg[128] = "/etc/binkd/binkd.cfg";
static char log_dir[64] = "/srv/log";
/* BACKEND=binkd: Mystic + binkd (Edison #1). BACKEND=monode: momail/avocado. */
static int  monode = 0;
static char monode_cfg[128] = "/etc/monode/node.yaml";
static char link_log[128] = "";             // пусто - по умолчанию для бэкенда

static char *trim(char *s) {                 // убрать пробелы/\r по краям (CRLF-конфиги)
	while (*s == ' ' || *s == '\t') s++;
	size_t l = strlen(s);
	while (l && (s[l-1] == ' ' || s[l-1] == '\t' || s[l-1] == '\r' || s[l-1] == '\n')) s[--l] = 0;
	return s;
}

static int load_cfg(const char *path) {
	FILE *f = fopen(path, "r");
	if (!f) {                                // без конфига молча работать с чужим адресом нельзя
		fprintf(stderr, "warn: %s: %s (using built-in defaults)\n", path, strerror(errno));
		return -1;
	}
	char buf[256];
	while (fgets(buf, sizeof buf, f)) {
		char *line = trim(buf);
		if (line[0] == '#' || line[0] == 0) continue;
		char *eq = strchr(line, '=');
		if (!eq) continue;
		*eq = 0;
		const char *key = trim(line), *val = trim(eq + 1);
		if      (!strcmp(key, "NODE_ADDR"))   snprintf(nodeaddr,   sizeof nodeaddr,   "%s", val);
		else if (!strcmp(key, "UPLINK_ADDR")) snprintf(uplink_addr,sizeof uplink_addr,"%s", val);
		else if (!strcmp(key, "BINKD_CFG"))   snprintf(binkd_cfg,  sizeof binkd_cfg,  "%s", val);
		else if (!strcmp(key, "LOG_DIR"))     snprintf(log_dir,    sizeof log_dir,    "%s", val);
		else if (!strcmp(key, "BACKEND")) {
			if      (!strcmp(val, "monode")) monode = 1;
			else if (!strcmp(val, "binkd"))  monode = 0;
			else fprintf(stderr, "warn: %s: BACKEND=%s unknown (binkd|monode), using %s\n",
			             path, val, monode ? "monode" : "binkd");
		}
		else if (!strcmp(key, "MONODE_CFG"))  snprintf(monode_cfg, sizeof monode_cfg, "%s", val);
		else if (!strcmp(key, "LINK_LOG"))    snprintf(link_log,   sizeof link_log,   "%s", val);
		else fprintf(stderr, "warn: %s: unknown key %s\n", path, key);
	}
	fclose(f);
	return 0;
}
static const char *svc_mailer(void) { return monode ? "momail"  : "binkd";  }
static const char *svc_bbs(void)    { return monode ? "avocado" : "mystic"; }
static const char *linklog(void) {
	if (link_log[0]) return link_log;
	return "/srv/log/binkd.log";
}

static void toast(const char *msg);
/* ---------- momail API (только BACKEND=monode) ---------- */
static char api_token[96] = "";
static int  api_port = 8080;
static void load_monode_api(void) {          // api_token/api_port из node.yaml
	FILE *f = fopen(monode_cfg, "r"); if (!f) return;
	char buf[256];
	while (fgets(buf, sizeof buf, f)) {
		char *l = trim(buf);
		if (!strncmp(l, "api_token:", 10)) {
			char *v = trim(l + 10); size_t n = strlen(v);
			if (n > 1 && (v[0] == '"' || v[0] == '\'') && v[n-1] == v[0]) { v[n-1] = 0; v++; }
			snprintf(api_token, sizeof api_token, "%s", v);
		} else if (!strncmp(l, "api_port:", 9)) api_port = atoi(trim(l + 9));
	}
	fclose(f);
	for (char *c = api_token; *c; c++)      // токен идёт в кавычках в конфиг curl
		if (!((*c >= 'A' && *c <= 'Z') || (*c >= 'a' && *c <= 'z') || (*c >= '0' && *c <= '9') || *c == '-' || *c == '_' || *c == '.'))
			{ api_token[0] = 0; break; }
}
/* curl без shell; параметры (с токеном) идут конфигом через stdin (-K -),
 * а не в argv - иначе токен виден любому пользователю в ps / /proc/PID/cmdline.
 * Конфиг крошечный (< PIPE_BUF) и пишется в pipe ДО fork: читатель ещё жив,
 * так что ни блокировки, ни SIGPIPE. */
static int curl_cfg(const char *cfg, char *out, size_t n) {
	int in[2], o[2];
	if (pipe2(in, O_CLOEXEC)) return -1;
	if (pipe2(o, O_CLOEXEC)) { close(in[0]); close(in[1]); return -1; }
	size_t len = strlen(cfg);
	int wrote = write(in[1], cfg, len) == (ssize_t)len;
	close(in[1]);
	pid_t pid = wrote ? fork() : -1;
	if (pid == 0) {
		int nul = open("/dev/null", O_WRONLY);
		dup2(in[0], 0); dup2(o[1], 1); if (nul >= 0) dup2(nul, 2);
		execlp("curl", "curl", "-s", "-K", "-", (char *)NULL);
		_exit(127);
	}
	close(in[0]); close(o[1]);
	if (pid < 0) { close(o[0]); return -1; }
	size_t r = 0; ssize_t k;
	while (r + 1 < n && ((k = read(o[0], out + r, n - 1 - r)) > 0 || (k < 0 && errno == EINTR)))
		if (k > 0) r += k;
	out[r] = 0;
	close(o[0]);
	while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) ;
	return r ? 0 : -1;
}
/* Если API завис (принимает соединение, но молчит) - каждый вызов держит UI
 * до max-time. Поэтому таймаут короткий, а после сбоя фоновые опросы
 * (mailer_status без force) делаем не чаще раза в API_BACKOFF секунд. */
#define API_BACKOFF 30
static long api_failed_at = -1000;
/* body == NULL - GET, иначе POST JSON. Ответ целиком в out. */
static int api(const char *path, const char *body, char *out, size_t n) {
	out[0] = 0;
	if (!api_token[0]) load_monode_api();
	if (!api_token[0]) return -1;
	char cfg[512];
	int l = snprintf(cfg, sizeof cfg,
		"url = \"http://127.0.0.1:%d%s\"\nmax-time = 1\n"
		"header = \"Authorization: Bearer %s\"\n", api_port, path, api_token);
	if (body) {
		l += snprintf(cfg + l, sizeof cfg - l, "header = \"Content-Type: application/json\"\ndata = \"");
		for (const char *c = body; *c && l < (int)sizeof cfg - 8; c++) {   // экранируем для конфига curl
			if (*c == '"' || *c == '\\') cfg[l++] = '\\';
			cfg[l++] = *c;
		}
		l += snprintf(cfg + l, sizeof cfg - l, "\"\n");
	}
	if (l >= (int)sizeof cfg) return -1;
	int rc = curl_cfg(cfg, out, n);
	if (rc) api_failed_at = g_tick;
	return rc;
}
static int json_str(const char *js, const char *key, char *out, size_t n) {
	char k[48]; snprintf(k, sizeof k, "\"%s\":\"", key);
	const char *p = strstr(js, k); if (!p) return -1;
	p += strlen(k); size_t i = 0;
	while (*p && *p != '"' && i + 1 < n) out[i++] = *p++;
	out[i] = 0; return 0;
}
static int json_num(const char *js, const char *key, long *v) {
	char k[48]; snprintf(k, sizeof k, "\"%s\":", key);
	const char *p = strstr(js, k); if (!p) return -1;
	*v = strtol(p + strlen(k), NULL, 10); return 0;
}
static struct { int ok, muted; long scan_in; char up[24]; char last[8]; long at; } ms = { .at = -100 };
/* recent_sessions - новые первыми: время конца первой завершённой сессии
 * (UTC в API) -> HH:MM по локальному времени */
static void last_session(const char *js, char *out, size_t n) {
	snprintf(out, n, "--:--");
	const char *rs = strstr(js, "\"recent_sessions\""); if (!rs) return;
	const char *p = strstr(rs, "\"state\":\"Finished\""); if (!p) return;
	p = strstr(p, "\"end_time\":\""); if (!p) return;
	struct tm tm = {0};
	if (sscanf(p + 12, "%4d-%2d-%2dT%2d:%2d:%2d", &tm.tm_year, &tm.tm_mon, &tm.tm_mday,
	           &tm.tm_hour, &tm.tm_min, &tm.tm_sec) != 6) return;
	tm.tm_year -= 1900; tm.tm_mon -= 1;
	time_t t = timegm(&tm); struct tm lt; localtime_r(&t, &lt);
	snprintf(out, n, "%02d:%02d", lt.tm_hour, lt.tm_min);
}
static void mailer_status(int force) {      // кэш на 3 с: curl на каждый кадр не нужен
	if (!monode || (!force && (g_tick - ms.at < 3 || g_tick - api_failed_at < API_BACKOFF))) return;
	ms.at = g_tick;
	static char buf[65536];                     // recent_sessions бывает длинным
	ms.ok = api("/api/status", NULL, buf, sizeof buf) == 0 && strstr(buf, "\"address\"");
	if (!ms.ok) { snprintf(ms.last, sizeof ms.last, "--:--"); return; }
	last_session(buf, ms.last, sizeof ms.last);
	ms.muted = strstr(buf, "\"muted\":true") != NULL;
	if (json_num(buf, "next_scan_in", &ms.scan_in)) ms.scan_in = -1;
	if (json_str(buf, "uptime", ms.up, sizeof ms.up)) snprintf(ms.up, sizeof ms.up, "?");
}
static void mailer_ctl(const char *action, const char *ok_msg) {
	char body[64], buf[512];
	snprintf(body, sizeof body, "{\"action\":\"%s\"}", action);
	int ok = api("/api/control", body, buf, sizeof buf) == 0 && strstr(buf, "\"status\":\"ok\"");
	toast(ok ? ok_msg : "API error");
	mailer_status(1);
}

static int run(const char *cmd, char *out, size_t n) {
	FILE *f = popen(cmd, "r"); if (!f) return -1;
	out[0] = 0; if (fgets(out, n, f)) { size_t l = strlen(out); if (l && out[l-1]=='\n') out[l-1]=0; }
	return pclose(f);
}
static int svc_active(const char *unit) {
	char b[64], cmd[128];
	snprintf(cmd, sizeof cmd, "systemctl is-active %s 2>/dev/null", unit);
	run(cmd, b, sizeof b);
	return strcmp(b, "active") == 0;
}
static long uptime_s(void) {
	FILE *f = fopen("/proc/uptime", "r"); double u = 0;
	if (f) { if (fscanf(f, "%lf", &u) != 1) u = 0; fclose(f); } return (long)u;
}
static void loadavg(char *b, size_t n) {
	FILE *f = fopen("/proc/loadavg", "r"); b[0]=0;
	if (f) { if (!fgets(b, n, f)) b[0]=0; fclose(f); }
	char *sp = strchr(b, ' '); if (sp) *sp = 0;
}
static void meminfo(long *used_mb, long *tot_mb) {
	FILE *f = fopen("/proc/meminfo", "r"); long tot=0, avail=0; char k[64]; long v;
	*used_mb = *tot_mb = 0; if (!f) return;
	while (fscanf(f, "%63s %ld kB\n", k, &v) == 2) {
		if (!strcmp(k, "MemTotal:")) tot = v;
		else if (!strcmp(k, "MemAvailable:")) { avail = v; break; }
	}
	fclose(f); *tot_mb = tot/1024; *used_mb = (tot-avail)/1024;
}
static long disk_free_mb(const char *path) {
	struct statvfs s; if (statvfs(path, &s)) return -1;
	return (long)((double)s.f_bavail * s.f_frsize / 1048576.0);
}
static void wlan_ip(char *b, size_t n) {
	run("ip -4 addr show wlan0 2>/dev/null | awk '/inet /{split($2,a,\"/\");print a[1];exit}'", b, n);
	if (!b[0]) snprintf(b, n, "no ip");
}
static void wlan_ssid(char *b, size_t n) {
	// ZT-интерфейс connman тоже считает "Wired" - берём только wifi-сервис
	run("connmanctl services 2>/dev/null | awk '/^\\*A/ && /wifi_/{print $2;exit}'", b, n);
	if (!b[0]) snprintf(b, n, "-");
}
static void zt_ip(char *b, size_t n) {         // адрес на zt*, без link-local 169.254
	run("ip -4 -o addr show 2>/dev/null | awk '$2 ~ /^zt/ && $4 !~ /^169\\.254/{split($4,a,\"/\");print a[1];exit}'", b, n);
	if (!b[0]) snprintf(b, n, "-");
}
static int wlan_signal(void) {
	char b[32]; run("awk 'NR==3{print int($4)}' /proc/net/wireless 2>/dev/null", b, sizeof b);
	return b[0] ? atoi(b) : 0;
}
static int count_files(const char *dir) {
	DIR *d = opendir(dir); if (!d) return -1; int n = 0; struct dirent *e;
	while ((e = readdir(d))) if (e->d_name[0] != '.') n++;
	closedir(d); return n;
}
static int count_regular(const char *dir) {   // только файлы, без подкаталогов
	DIR *d = opendir(dir); if (!d) return -1; int n = 0; struct dirent *e;
	while ((e = readdir(d))) if (e->d_name[0] != '.' && e->d_type == DT_REG) n++;
	closedir(d); return n;
}
/* время последней успешной сессии, HH:MM */
static void link_last(char *b, size_t n) {
	if (monode) {          // из API (recent_sessions), лог не читаем
		mailer_status(0);
		snprintf(b, n, "%s", ms.last[0] ? ms.last : "--:--");
		return;
	}
	char cmd[256];         // + 09 Dec 16:46:23 [3938] done (to 2:5030/731@fidonet, OK, ...
	snprintf(cmd, sizeof cmd, "awk '/ done /{t=$4} END{print substr(t,1,5)}' '%s' 2>/dev/null", linklog());
	run(cmd, b, n);
	if (!b[0]) snprintf(b, n, "--:--");
}

/* ---------- экраны ---------- */

static void human_uptime(char *b, size_t n) {
	long u = uptime_s();
	if (u >= 86400) snprintf(b, n, "%ldd %ldh", u/86400, (u%86400)/3600);
	else snprintf(b, n, "%ldh %ldm", u/3600, (u%3600)/60);
}

static void screen_node(void) {
	char b[32]; cls();
	text(0, 0, nodeaddr, 0);
	snprintf(b, sizeof b, "BBS %s", svc_active(svc_bbs()) ? "up" : "DOWN");
	text(0, 2, b, 0);
	if (monode) {                               // как на дашборде momail
		mailer_status(0);
		if (!ms.ok) text(0, 5, "api --", 0);
		else {
			char u[24]; snprintf(u, sizeof u, "%s", ms.up);
			size_t l = strlen(u);                   // HH:MM:SS -> HH:MM
			if (l >= 8 && u[l-3] == ':') u[l-3] = 0;
			snprintf(b, sizeof b, strlen(u) <= 7 ? "up %s" : "%s", u);
			text(0, 1, b, 0);
			if (ms.muted) text(0, 5, "MUTED", 1);
			else { snprintf(b, sizeof b, "scan %lds", ms.scan_in); text(0, 5, b, 0); }
		}
	}
	int m = monode ? count_regular("/etc/monode/data/inbound")
	               : count_files("/opt/mystic/echomail/in");
	if (m < 0 && !monode) m = count_files("/opt/mystic/netmail");
	if (m < 0) snprintf(b, sizeof b, "IN n/a"); else snprintf(b, sizeof b, "IN %d", m);
	text(0, 3, b, 0);
	snprintf(b, sizeof b, "%s %s", monode ? "MAIL" : "BINK", svc_active(svc_mailer()) ? "up" : "off");
	text(0, 4, b, 0);
}
static void screen_link(void) {
	static char st[16], last[16]; static long fetched = -1;
	char b[48]; cls();
	if (g_tick != fetched) {                   // экран быстрый (бегущая строка),
		fetched = g_tick;                       // данные - раз в секунду
		snprintf(st, sizeof st, "%s %s", monode ? "mom" : "bnk", svc_active(svc_mailer()) ? "idle" : "off");
		link_last(last, sizeof last);
	}
	text(0, 0, "-- LINK --", 0);
	text(0, 1, st, 0);
	snprintf(b, sizeof b, "last %s", last); text(0, 2, b, 0);
	snprintf(b, sizeof b, "up %s", uplink_addr); text_marquee(0, 3, COLS, b, 0);
	text(0, 4, "port 24554", 0);
}
static void screen_sys(void) {
	char b[32], t[16]; long um, tm; cls();
	text(0, 0, "-- SYS --", 0);
	human_uptime(t, sizeof t); snprintf(b, sizeof b, "up %s", t); text(0, 1, b, 0);
	loadavg(t, sizeof t);      snprintf(b, sizeof b, "ld %s", t); text(0, 2, b, 0);
	meminfo(&um, &tm);         snprintf(b, sizeof b, "m %ld/%ld", um, tm); text(0, 3, b, 0);
	long d = disk_free_mb("/");
	if (d >= 1024) snprintf(b, sizeof b, "d %.1fG", d/1024.0);
	else snprintf(b, sizeof b, "d %ldM", d);
	text(0, 4, b, 0);
}
static void screen_net(void) {
	static char ip[32] = "", ssid[32] = "", zt[32] = "";
	static int sig = 0;
	static long last_fetch_s = -1;
	char b[32]; cls();
	text(0, 0, "-- NET --", 0);
	if (g_tick != last_fetch_s) {           // данные обновляем раз в секунду,
		last_fetch_s = g_tick;              // не на каждый кадр анимации
		wlan_ip(ip, sizeof ip);
		wlan_ssid(ssid, sizeof ssid);
		zt_ip(zt, sizeof zt);
		sig = wlan_signal();
	}
	text_marquee(0, 1, COLS, ip, 0);
	text_marquee(0, 2, COLS, ssid, 0);
	snprintf(b, sizeof b, "zt %s", zt); text_marquee(0, 3, COLS, b, 0);
	snprintf(b, sizeof b, "sig %ddBm", sig); text(0, 4, b, 0);
	if (sig) bar(5, sig > -50 ? 100 : sig < -90 ? 5 : (sig + 95) * 2);
}
static void screen_clock(void) {
	char b[16]; time_t now = time(NULL); struct tm tm; localtime_r(&now, &tm);
	cls();
	snprintf(b, sizeof b, "%02d:%02d", tm.tm_hour, tm.tm_min);
	int tw = (int)strlen(b) * 12;                      // ширина цифр x2
	int th = 14;
	int maxx = W - tw > 0 ? W - tw : 0;
	int maxy = H - th > 0 ? H - th : 0;
	// один проход от края до края - 10 минут (600 сек), по осям со сдвигом фазы
	int ox = triangle_wave(g_tick, maxx, 600);
	int oy = triangle_wave(g_tick + 150, maxy, 530);
	for (int i = 0; b[i]; i++) {                       // двойной размер
		const uint8_t *g = font5x7[(unsigned char)b[i]-32];
		for (int c = 0; c < 5; c++) for (int r = 0; r < 7; r++)
			if ((g[c] >> r) & 1) {
				int X = ox + i*12 + c*2, Y = oy + r*2;
				px(X,Y,1); px(X+1,Y,1); px(X,Y+1,1); px(X+1,Y+1,1);
			}
	}
}

/* ---------- меню ---------- */

enum { M_POLL, M_MUTE, M_SCAN, M_RELOAD, M_BACKUP, M_RESTORE, M_SVC, M_NET,
       M_INFO, M_REBOOT, M_OFF, M_EXIT };
static int menu_ids[16], menu_n = 0;
static void build_menu(void) {               // пункты momail - только для monode
	menu_n = 0;
	menu_ids[menu_n++] = M_POLL;
	if (monode) { menu_ids[menu_n++] = M_MUTE; menu_ids[menu_n++] = M_SCAN; menu_ids[menu_n++] = M_RELOAD; }
	int rest[] = { M_BACKUP, M_RESTORE, M_SVC, M_NET, M_INFO, M_REBOOT, M_OFF, M_EXIT };
	for (unsigned i = 0; i < sizeof rest / sizeof rest[0]; i++) menu_ids[menu_n++] = rest[i];
}
static const char *menu_label(int id) {
	switch (id) {
	case M_POLL:    return "Poll now";
	case M_MUTE:    return ms.muted ? "Unmute" : "Mute";
	case M_SCAN:    return "Rescan";
	case M_RELOAD:  return "Reload cfg";
	case M_BACKUP:  return "Backup";
	case M_RESTORE: return "Restore";
	case M_SVC:     return "Services";
	case M_NET:     return "Network";
	case M_INFO:    return "Info";
	case M_REBOOT:  return "Reboot";
	case M_OFF:     return "Power off";
	default:        return "Exit";
	}
}

static void draw_menu(int sel, int top) {
	cls(); text(0, 0, "== MENU ==", 0);
	for (int i = 0; i < 5 && top + i < menu_n; i++) {
		char b[16]; snprintf(b, sizeof b, "%-10s", menu_label(menu_ids[top + i]));
		text(0, 1 + i, b, top + i == sel);
	}
}
static void toast(const char *msg) {
	cls(); text(0, 2, msg, 0); fb_flush(0, 0); sleep(1);
}
/* Фоновые задания (poll/backup/restore). Одновременно - только одно: два
 * параллельных fido-backup/fido-restore могут испортить бэкап. Без shell:
 * значения из конфига идут в argv как есть (пробелы/спецсимволы безопасны,
 * нет обрезки длинной командной строки). Лог открываем сами: если LOG_DIR
 * недоступен, задание всё равно запускается (вывод в /dev/null), а на экране
 * видно предупреждение - раньше sh молча не запускал команду вовсе. */
static pid_t job_pid = 0;

/* uid/gid из /etc/passwd без NSS (статическая сборка, BusyBox-система) */
static int lookup_user(const char *name, uid_t *uid, gid_t *gid) {
	FILE *f = fopen("/etc/passwd", "r"); if (!f) return -1;
	char line[256]; size_t nl = strlen(name); int rc = -1;
	while (fgets(line, sizeof line, f)) {
		if (strncmp(line, name, nl) || line[nl] != ':') continue;
		char *pw = line + nl + 1, *p = strchr(pw, ':');   // поле пароля может быть пустым
		char *e1, *e2;
		if (p) {
			unsigned long u = strtoul(p + 1, &e1, 10);
			if (e1 != p + 1 && *e1 == ':') {
				unsigned long g = strtoul(e1 + 1, &e2, 10);
				if (e2 != e1 + 1 && *e2 == ':') { *uid = u; *gid = g; rc = 0; }
			}
		}
		break;
	}
	fclose(f); return rc;
}

static void reap_job(void) {                 // зовётся из главного цикла: без зомби
	if (job_pid > 0 && waitpid(job_pid, NULL, WNOHANG) == job_pid) job_pid = 0;
}
static void spawn_job_as(const char *what, const char *logname, char *const argv[], const char *user) {
	reap_job();
	if (job_pid > 0) { toast("busy"); return; }
	char logpath[128];
	snprintf(logpath, sizeof logpath, "%s/%s", log_dir, logname);
	mkdir(log_dir, 0755);                    // EEXIST - норма
	int fd = open(logpath, O_WRONLY | O_CREAT | O_TRUNC | O_NOFOLLOW | O_CLOEXEC, 0644);
	int logged = fd >= 0;
	if (!logged) fd = open("/dev/null", O_WRONLY | O_CLOEXEC);
	pid_t pid = fork();
	if (pid < 0) { if (fd >= 0) close(fd); toast("fork failed"); return; }
	if (pid == 0) {
		setsid();
		if (fd >= 0) { dup2(fd, 1); dup2(fd, 2); }
		if (user) {                          // poll-файлы должны принадлежать владельцу outbound
			uid_t u; gid_t g;               // причину пишем в лог задания, а не молча _exit
			if (lookup_user(user, &u, &g)) {
				fprintf(stderr, "fidomon: user '%s' not found in /etc/passwd\n", user); _exit(126);
			}
			// setgroups - иначе дочерний процесс сохранит доп. группы root (gid 0)
			if (setgroups(0, NULL) || setgid(g) || setuid(u)) {
				fprintf(stderr, "fidomon: drop to %s (%u:%u): %s\n", user,
				        (unsigned)u, (unsigned)g, strerror(errno)); _exit(126);
			}
		}
		execvp(argv[0], argv);
		fprintf(stderr, "fidomon: exec %s: %s\n", argv[0], strerror(errno));
		_exit(127);
	}
	job_pid = pid;
	if (fd >= 0) close(fd);
	toast(logged ? what : "no log dir!");
}
static void spawn_job(const char *what, const char *logname, char *const argv[]) {
	spawn_job_as(what, logname, argv, NULL);
}
static void do_backup(void) {
	char *argv[] = { "fido-backup", NULL };
	spawn_job("backup...", "backup.log", argv);
}
static void do_restore(void) {
	char *argv[] = { "fido-restore", NULL };
	spawn_job("restoring", "restore.log", argv);
}
static void do_poll(void) {
	if (monode) {   // poll-файл в outbound; звонит сам демон momail
		char *argv[] = { "momail", "-c", monode_cfg, "-q", uplink_addr, NULL };
		spawn_job_as("polling...", "poll.log", argv, "monode");
		return;
	}
	char target[48];
	snprintf(target, sizeof target, "%s@fidonet", uplink_addr);
	char *argv[] = { "binkd", "-c", "-p", "-P", target, binkd_cfg, NULL };
	spawn_job("polling...", "poll.log", argv);
}
static int confirm(const char *what) {
	cls(); text(0, 1, what, 0); text(0, 3, "A=yes", 0); text(0, 4, "B=no", 0);
	fb_flush(0, 0); return 0;   // подтверждение обрабатывается в основном цикле
}

/* ---------- главный цикл ---------- */

static volatile sig_atomic_t stop = 0;
static void on_sig(int s) { (void)s; stop = 1; }

int main(int argc, char **argv) {
	const char *fbdev = "/dev/fb0", *indev = "/dev/input/event0";
	const char *cfgpath = "/etc/fidomon/fidomon.cfg";
	int cfg_explicit = 0;
	for (int i = 1; i < argc; i++) if (!strcmp(argv[i], "-c") && i+1 < argc) { cfgpath = argv[++i]; cfg_explicit = 1; }
	if (load_cfg(cfgpath) < 0 && cfg_explicit) return 1;   // явно указанный -c обязан читаться
	for (int i = 1; i < argc; i++) {
		if (!strcmp(argv[i], "-t")) test_mode = 1;
		else if (!strcmp(argv[i], "-s") && i+1 < argc) start_screen = ((atoi(argv[++i]) % 4) + 4) % 4;
		else if (!strcmp(argv[i], "-c") && i+1 < argc) i++;    // уже обработано выше
		else if (!strcmp(argv[i], "-f") && i+1 < argc) fbdev = argv[++i];
		else if (!strcmp(argv[i], "-i") && i+1 < argc) indev = argv[++i];
		else if (!strcmp(argv[i], "-a") && i+1 < argc) snprintf(nodeaddr, sizeof nodeaddr, "%s", argv[++i]);
		else { fprintf(stderr, "usage: %s [-t] [-s screen] [-f fb] [-i input] [-a addr] [-c cfg]\n", argv[0]); return 1; }
	}
	signal(SIGINT, on_sig); signal(SIGTERM, on_sig);

	if (!test_mode) {
		fbfd = open(fbdev, O_RDWR);
		if (fbfd < 0) { perror(fbdev); return 1; }
		struct fb_var_screeninfo v; struct fb_fix_screeninfo f;
		ioctl(fbfd, FBIOGET_VSCREENINFO, &v); ioctl(fbfd, FBIOGET_FSCREENINFO, &f);
		fblen = f.smem_len;
		fbmem = mmap(NULL, fblen, PROT_READ|PROT_WRITE, MAP_SHARED, fbfd, 0);
		if (fbmem == MAP_FAILED) { perror("mmap"); return 1; }
	}
	int in = open(indev, O_RDONLY | O_NONBLOCK);
	if (in < 0 && !test_mode) fprintf(stderr, "warn: %s: %s\n", indev, strerror(errno));

	int screen = start_screen, nscreens = 4, menu = 0, sel = 0, top = 0;
	build_menu();
	long idle_ms = 0, pending = 0; int sleeping = 0;
	const long IDLE_CLOCK_MS = 60L * 1000;              // минута простоя - часы-скринсейвер
	const long IDLE_OFF_MS   = IDLE_CLOCK_MS + 600L * 1000;  // ещё 10 минут - гасим панель
	long last_ms = now_ms();

	while (!stop) {
		// на экране сети строка может бежать - опрашиваем чаще для плавности,
		// на остальных экранах redraw раз в секунду вполне достаточно
		int poll_ms = (!menu && !pending && (screen == 1 || screen == 3) && idle_ms <= IDLE_CLOCK_MS) ? 80 : 1000;
		struct pollfd p = { .fd = in, .events = POLLIN };
		int ready = in >= 0 ? poll(&p, 1, poll_ms) : (usleep(poll_ms * 1000), 0);
		int pressed = 0, code = 0;

		reap_job();
		long t = now_ms(), dt = t - last_ms; last_ms = t;
		g_tick = t / 1000;

		if (ready > 0) {
			struct input_event ev;
			while (read(in, &ev, sizeof ev) == sizeof ev)
				if (ev.type == EV_KEY && ev.value == 1) { pressed = 1; code = ev.code; }
		}
		if (pressed && sleeping) {                      // первое нажатие просто будит
			sleeping = 0; idle_ms = 0;
			continue;
		}
		if (pressed) {
			idle_ms = 0;
			if (pending) {                               // ждём подтверждения
				if (code == BTN_A) {
					if (pending == 3) do_restore();
					else { toast(pending==1?"rebooting":"halting");
					       system(pending==1?"systemctl reboot":"systemctl poweroff"); }
				}
				pending = 0; menu = 1;
			} else if (menu) {
				switch (code) {
				case BTN_UP:    if (sel > 0) sel--; if (sel < top) top = sel; break;
				case BTN_DOWN:  if (sel < menu_n-1) sel++; if (sel > top+4) top = sel-4; break;
				case BTN_CENTER: case BTN_B:
					if (code == BTN_B) { menu = 0; break; }
					switch (menu_ids[sel]) {
					case M_POLL:   do_poll(); break;
					case M_MUTE:   if (ms.muted) mailer_ctl("unmute", "unmuted");
					               else          mailer_ctl("mute",   "muted");
					               break;
					case M_SCAN:   mailer_ctl("force_scan", "rescan"); break;
					case M_RELOAD: mailer_ctl("reload_config", "reloaded"); break;
					case M_BACKUP: do_backup(); break;
					case M_RESTORE: pending = 3; confirm("Restore?"); break;
					case M_SVC: { char b[16];
						snprintf(b, sizeof b, "%s %s", svc_bbs(), svc_active(svc_bbs()) ? "up" : "DN");
						toast(b);
						snprintf(b, sizeof b, "%s %s", svc_mailer(), svc_active(svc_mailer()) ? "up" : "DN");
						toast(b); } break;
					case M_NET:    { char ip[32]; wlan_ip(ip, sizeof ip); toast(ip); } break;
					case M_INFO:   toast(nodeaddr); break;
					case M_REBOOT: pending = 1; confirm("Reboot?"); break;
					case M_OFF:    pending = 2; confirm("Power off?"); break;
					case M_EXIT:   menu = 0; break;
					} break;
				default: break;
				}
			} else {
				switch (code) {
				case BTN_RIGHT: screen = (screen + 1) % nscreens; break;
				case BTN_LEFT:  screen = (screen + nscreens - 1) % nscreens; break;
				case BTN_CENTER: mailer_status(1); build_menu(); menu = 1; sel = top = 0; break;
				default: break;
				}
			}
		} else idle_ms += dt;

		if (idle_ms > IDLE_OFF_MS) {            // панель выключена - рисовать нечего
			sleeping = 1;
			cls(); fb_flush(0, 0);
			continue;
		}
		if (pending) { fb_flush(0, 0); continue; }
		if (menu)                      draw_menu(sel, top);
		else if (idle_ms > IDLE_CLOCK_MS) screen_clock();
		else switch (screen) {
			case 0: screen_node(); break;
			case 1: screen_link(); break;
			case 2: screen_sys();  break;
			case 3: screen_net();  break;
		}
		fb_flush(0, 0);
		if (test_mode && idle_ms > 3000) break;
	}
	cls(); fb_flush(0, 0);
	if (fbmem) munmap(fbmem, fblen);
	if (fbfd >= 0) close(fbfd);
	if (in >= 0) close(in);
	return 0;
}
