package com.fundanalysis.plugin;

import java.util.List;

/**
 * 主程序提供的人员写成后端接收的 JSON。请求格式见后端 {@code internal/api/host.go}(hostPersonBatch):
 *
 * <pre>{@code
 * {"case":{"id":…,"name":…,"number":…,"note":…},"replace":false,
 *  "rows":[{"name":"陈志强","id_no":"440100199001011234","attrs":[{"kind":"phone","value":"13800138000"}]}]}
 * }</pre>
 */
final class PersonJson {

    private PersonJson() {}

    /**
     * @param caseRef 案件,格式见 {@link TransactionJson#caseRef}
     * @param replace 全量替换的第一批传 true
     */
    static String batch(String caseRef, boolean replace, List<FundAnalysisPlugin.PersonInfo> rows) {
        StringBuilder out = new StringBuilder(rows.size() * 256 + 96);
        out.append("{\"case\":").append(caseRef)
                .append(",\"replace\":").append(replace)
                .append(",\"rows\":[");
        for (int i = 0; i < rows.size(); i++) {
            if (i > 0) out.append(',');
            append(out, rows.get(i));
        }
        return out.append("]}").toString();
    }

    private static void append(StringBuilder out, FundAnalysisPlugin.PersonInfo row) {
        out.append("{\"name\":");
        JsonText.appendQuoted(out, row.name());
        if (!row.idNo().isEmpty()) { // 证照号码为空时省略这个字段
            out.append(",\"id_no\":");
            JsonText.appendQuoted(out, row.idNo());
        }
        out.append(",\"attrs\":[");
        for (int i = 0; i < row.attrs().size(); i++) {
            if (i > 0) out.append(',');
            FundAnalysisPlugin.PersonAttr a = row.attrs().get(i);
            out.append("{\"kind\":");
            JsonText.appendQuoted(out, a.kind());
            out.append(",\"value\":");
            JsonText.appendQuoted(out, a.value());
            if (!a.vtype().isEmpty()) {
                out.append(",\"vtype\":");
                JsonText.appendQuoted(out, a.vtype());
            }
            out.append('}');
        }
        out.append("]}");
    }
}
