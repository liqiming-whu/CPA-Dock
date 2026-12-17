/* CPA v1 ABI fixture, no imports, I/O, host callbacks or real commands.
   Only build in an isolated test directory. Never package with the app. */
#include <stddef.h>

typedef struct { const char *data; size_t length; } Buffer;
typedef struct {
    unsigned version;
    int (*call)(const char *, const void *, size_t, Buffer *);
    void (*release)(void *, size_t);
    void (*shutdown)(void);
} Plugin;

static int reply(const char *method, const void *input, size_t len, Buffer *out) {
    static const char metadata[] =
        "{\"ok\":true,\"result\":{\"schema_version\":1,\"metadata\":{"
        "\"Name\":\"dock-probe\",\"Version\":\"1.0.0\",\"Author\":\"local-test\","
        "\"GitHubRepository\":\"https://github.com/liqiming-whu/CPA-Dock\",\"ConfigFields\":[]},"
        "\"capabilities\":{\"command_line_plugin\":true},\"Flags\":[]}}";
    out->data = metadata;
    out->length = sizeof(metadata) - 1;
    return 0;
}
static void release(void *p, size_t len) {}
static void shutdown(void) {}

#if defined(_WIN32)
__declspec(dllexport)
#endif
int cliproxy_plugin_init(void *host, Plugin *api) {
    api->version = 1;
    api->call = reply;
    api->release = release;
    api->shutdown = shutdown;
    return 0;
}
