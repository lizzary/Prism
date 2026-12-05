#include <onnxruntime_c_api.h>

extern void prismONNXLog(int severity, char *category, char *id, char *location, char *message);

static void ORT_API_CALL prismLogCallback(void *param, OrtLoggingLevel severity, const char *category,
                                          const char *id, const char *location, const char *message) {
    prismONNXLog(severity, (char *)category, (char *)id, (char *)location, (char *)message);
}

static inline const OrtApi *prismLogAPI(uintptr_t symbol, const char **version) {
    const OrtApiBase *base = ((const OrtApiBase *(ORT_API_CALL *)(void))symbol)();
    *version = base->GetVersionString();
    // The logging and release functions below are all present in API version 1.
    return base->GetApi(1);
}

static inline const char *prismCreateLogEnv(const OrtApi *api, OrtEnv **env, OrtStatus **status) {
    *status = api->CreateEnvWithCustomLogger(prismLogCallback, NULL, ORT_LOGGING_LEVEL_WARNING, "Prism", env);
    return *status ? api->GetErrorMessage(*status) : NULL;
}

static inline void prismReleaseLogEnv(const OrtApi *api, OrtEnv *env, OrtStatus *status) {
    if (status) api->ReleaseStatus(status);
    if (env) api->ReleaseEnv(env);
}
