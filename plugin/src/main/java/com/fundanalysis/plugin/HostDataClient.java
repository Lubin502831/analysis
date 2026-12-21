package com.fundanalysis.plugin;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;

/**
 * 把主程序提供的流水和人员送进后端的通道(后端一侧见 {@code internal/api/host.go}):
 *
 * <pre>
 * POST /api/host/transactions        提交一批流水
 *     → {"ok":true,"data":{"received":本批笔数,"total":案件里主程序提供的流水总笔数}}
 * POST /api/host/transactions/clear  清掉主程序提供给某个案件的全部流水
 * POST /api/host/persons             提交一批人员
 *     → {"ok":true,"data":{"received":本批条数,"total":案件里主程序提供的人员总数}}
 * POST /api/host/persons/clear       清掉主程序提供给某个案件的全部人员
 * </pre>
 *
 * <p>只在插件的入库线程上使用。
 */
final class HostDataClient {

    /** 后端明确拒绝了这一批(例如第 N 笔数据有问题);message 可以直接给主程序看 */
    static final class Rejected extends IOException {
        private static final long serialVersionUID = 1L;

        private final int status;

        Rejected(String message, int status) {
            super(message);
            this.status = status;
        }

        int status() {
            return status;
        }
    }

    /** 后端接收了一批之后的结果 */
    record Accepted(long received, long total) {}

    private static final Duration CONNECT_TIMEOUT = Duration.ofSeconds(3);
    /** 一批(2000 笔)通常几十毫秒;给得宽,机器很忙或后端正在算统计时不至于误判为失败 */
    private static final Duration REQUEST_TIMEOUT = Duration.ofMinutes(2);

    private final HttpClient http;

    HostDataClient() {
        http = HttpClient.newBuilder()
                .version(HttpClient.Version.HTTP_1_1)
                .proxy(HttpClient.Builder.NO_PROXY) // 只连本机的后端,不经过系统代理
                .connectTimeout(CONNECT_TIMEOUT)
                .build();
    }

    /** 提交一批流水;body 的格式见 {@link TransactionJson#batch} */
    Accepted send(String baseUrl, String body) throws IOException, InterruptedException {
        String json = post(baseUrl + "/api/host/transactions", body);
        return new Accepted(JsonText.numberField(json, "received", 0), JsonText.numberField(json, "total", 0));
    }

    /** 清掉主程序提供给某个案件的全部流水;caseRef 的格式见 {@link TransactionJson#caseRef} */
    void clear(String baseUrl, String caseRef) throws IOException, InterruptedException {
        post(baseUrl + "/api/host/transactions/clear", "{\"case\":" + caseRef + "}");
    }

    /** 提交一批人员;body 的格式见 {@link PersonJson#batch} */
    Accepted sendPersons(String baseUrl, String body) throws IOException, InterruptedException {
        String json = post(baseUrl + "/api/host/persons", body);
        return new Accepted(JsonText.numberField(json, "received", 0), JsonText.numberField(json, "total", 0));
    }

    /** 清掉主程序提供给某个案件的全部人员 */
    void clearPersons(String baseUrl, String caseRef) throws IOException, InterruptedException {
        post(baseUrl + "/api/host/persons/clear", "{\"case\":" + caseRef + "}");
    }

    /** 发送并返回应答正文;后端返回错误状态时抛出 {@link Rejected} */
    private String post(String url, String body) throws IOException, InterruptedException {
        HttpRequest request = HttpRequest.newBuilder(URI.create(url))
                .timeout(REQUEST_TIMEOUT)
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(body, StandardCharsets.UTF_8))
                .build();
        HttpResponse<String> response = http.send(request, HttpResponse.BodyHandlers.ofString(StandardCharsets.UTF_8));
        if (response.statusCode() / 100 != 2) {
            String message = JsonText.stringField(response.body(), "message");
            throw new Rejected(message != null ? message : "研判服务返回 HTTP " + response.statusCode(),
                    response.statusCode());
        }
        return response.body();
    }

    void close() {
        http.close();
    }
}
