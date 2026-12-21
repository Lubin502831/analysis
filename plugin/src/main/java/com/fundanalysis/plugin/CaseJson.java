package com.fundanalysis.plugin;

/**
 * 交给页面的案件的 JSON 形式:{@code {"id":…,"name":…,"number":…,"note":…}}。
 * 字符串转义见 {@link JsonText}。
 */
final class CaseJson {

    private CaseJson() {}

    /** 案件转成 JSON;没有案件返回 null */
    static String of(FundAnalysisPlugin.CaseInfo info) {
        if (info == null) return null;
        return "{\"id\":" + JsonText.quote(info.id())
                + ",\"name\":" + JsonText.quote(info.name())
                + ",\"number\":" + JsonText.quote(info.number())
                + ",\"note\":" + JsonText.quote(info.note()) + "}";
    }
}
