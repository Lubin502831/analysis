package com.fundanalysis.plugin;

import java.math.BigDecimal;
import java.time.LocalDateTime;
import java.time.format.DateTimeFormatter;
import java.util.List;

/**
 * 主程序提供的流水写成后端接收的 JSON。请求格式见后端 {@code internal/api/host.go}(hostTxnBatch):
 *
 * <pre>{@code
 * {"case":{"id":…,"name":…,"number":…,"note":…},"replace":false,"last":false,"owner":"户名",
 *  "rows":[{"trade_time":"2024-03-11 09:30:00","direction":"out","amount":1200.5,…}]}
 * }</pre>
 */
final class TransactionJson {

    /** 与上传解析一致:交易时间按本地时区、精确到秒,不带时区 */
    private static final DateTimeFormatter TIME = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss");

    private TransactionJson() {}

    /**
     * 请求里的 case。交流水的案件正是主程序当前交给插件的案件时,把名称、编号、备注一并带上,
     * 后端据此同步案件信息;否则只给标识——案件还不存在时后端会按标识建立,已存在的不改动。
     */
    static String caseRef(FundAnalysisPlugin.CaseInfo current, String caseId) {
        StringBuilder out = new StringBuilder("{\"id\":");
        JsonText.appendQuoted(out, caseId);
        if (current != null && current.id().equals(caseId)) {
            out.append(",\"name\":");
            JsonText.appendQuoted(out, current.name());
            out.append(",\"number\":");
            JsonText.appendQuoted(out, current.number());
            out.append(",\"note\":");
            JsonText.appendQuoted(out, current.note());
        }
        return out.append('}').toString();
    }

    /**
     * @param owner   这批流水的本方户名;为空时后端归到「主程序提供的流水」
     * @param replace 全量替换的第一批传 true
     * @param last    这次交付的最后一批传 true,后端据此预热统计
     */
    static String batch(String caseRef, String owner, boolean replace, boolean last,
            List<FundAnalysisPlugin.TransactionInfo> rows) {
        StringBuilder out = new StringBuilder(rows.size() * 384 + 128);
        out.append("{\"case\":").append(caseRef)
                .append(",\"replace\":").append(replace)
                .append(",\"last\":").append(last)
                .append(",\"owner\":");
        JsonText.appendQuoted(out, owner);
        out.append(",\"rows\":[");
        for (int i = 0; i < rows.size(); i++) {
            if (i > 0) out.append(',');
            append(out, rows.get(i));
        }
        return out.append("]}").toString();
    }

    private static void append(StringBuilder out, FundAnalysisPlugin.TransactionInfo row) {
        out.append("{\"trade_time\":\"").append(row.time().format(TIME)).append("\",\"direction\":");
        JsonText.appendQuoted(out, row.direction());
        // 金额一律按正数交(带符号的取绝对值),收支由 direction 表达
        out.append(",\"amount\":").append(number(row.amount().abs()))
                .append(",\"balance\":").append(row.balance() == null ? "0" : number(row.balance()));
        text(out, ",\"own_account\":", row.ownAccount());
        text(out, ",\"counter_name\":", row.counterName());
        text(out, ",\"counter_account\":", row.counterAccount());
        text(out, ",\"counter_bank\":", row.counterBank());
        text(out, ",\"summary\":", row.summary());
        text(out, ",\"channel\":", row.channel());
        text(out, ",\"ref\":", row.ref());
        text(out, ",\"raw\":", row.raw());
        out.append('}');
    }

    /** 省略值为空的字段,请求体小一些 */
    private static void text(StringBuilder out, String key, String value) {
        if (value == null || value.isEmpty()) return;
        out.append(key);
        JsonText.appendQuoted(out, value);
    }

    /** 不用科学计数法,后端按浮点数解析 */
    private static String number(BigDecimal value) {
        return value.toPlainString();
    }
}
