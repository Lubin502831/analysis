package com.fundanalysis.plugin.demo;

import com.fundanalysis.plugin.FundAnalysisPlugin;
import com.fundanalysis.plugin.FundAnalysisPlugin.PersonInfo;

import java.util.ArrayList;
import java.util.List;

/**
 * 演示主程序"自己手里的"人员档案:为每个样例案件生成一批固定的人员,由主程序经
 * {@code FundAnalysisPlugin.setPersons} 交给插件。真实的主程序在这里换成从自己数据库里查出来的人员。
 *
 * <p>同一案件每次生成都相同:里面有本案几张卡的主人是页面上能关联出"名下卡",
 * 有几个流水里出现过的对手户名是能关联出"作为交易对手"的统计,
 * 另外还有两个与案件有关、但流水里没出现过的人。
 */
final class SamplePersons {

    private SamplePersons() {}

    /** 流水里出现过的对手户名里,取前几个也录进人员档案 */
    private static final int COUNTERPARTS = 3;
    /** 与案件有关、但流水里没出现过的人数 */
    private static final int RELATED = 2;
    private static final String[] STREETS = {"天河区黄埔大道西", "越秀区中山五路", "海珠区江南大道中", "白云区机场路"};
    private static final String[] EMPLOYERS = {"广州市某某商贸有限公司", "某某物流有限公司", "个体经营", "某某科技有限公司"};

    /** 案件的全部人员 */
    static List<PersonInfo> of(FundAnalysisPlugin.CaseInfo info) {
        List<PersonInfo> out = new ArrayList<>();
        int i = 0;
        for (String owner : SampleTransactions.owners(info)) {
            out.add(resident(owner, idNumber(i), phone(info, i), i));
            i++;
        }
        for (int k = 0; k < COUNTERPARTS && k < SampleTransactions.people().size(); k++) {
            String name = SampleTransactions.people().get(k);
            out.add(PersonInfo.builder(name)
                    .phone(phone(info, i))
                    .other("对手户名(银行给的流水里就是脱敏的)")
                    .build());
            i++;
        }
        for (int k = 0; k < RELATED; k++) {
            String name = "关联人员" + (char) ('甲' + k);
            out.add(resident(name, idNumber(i), phone(info, i), i));
            i++;
        }
        return out;
    }

    /** 在案件的全部人员之后再追加 count 人,用来演示主程序追加人员 */
    static List<PersonInfo> extra(FundAnalysisPlugin.CaseInfo info, int count) {
        List<PersonInfo> out = new ArrayList<>(count);
        for (int k = 1; k <= count; k++) {
            out.add(PersonInfo.builder("新增人员" + k).phone(phone(info, countOf(info) + k)).build());
        }
        return out;
    }

    /** {@link #of} 生成的人数 */
    static int countOf(FundAnalysisPlugin.CaseInfo info) {
        return SampleTransactions.owners(info).size() + COUNTERPARTS + RELATED;
    }

    /** 有证照号码、电话、住址、单位的本地的一个人 */
    private static PersonInfo resident(String name, String idNo, String phone, int i) {
        return PersonInfo.builder(name).idNo(idNo)
                .phone(phone)
                .address("广州市" + STREETS[i % STREETS.length] + (18 + i * 7) + "号")
                .employer(EMPLOYERS[i % EMPLOYERS.length])
                .build();
    }

    /** 18 位的样例证照号码:地区码 440100 + 出生日期 + 顺序码 */
    private static String idNumber(int i) {
        return String.format("44010019%02d%02d%02d%04d", 60 + (i * 7) % 40, 1 + (i * 5) % 12, 1 + (i * 11) % 28, 1000 + (i * 37) % 9000);
    }

    /** 11 位的样例手机号,由案件标识和序号决定 */
    private static String phone(FundAnalysisPlugin.CaseInfo info, int i) {
        long tail = Math.abs((info.id().hashCode() * 31L + i * 104729L) % 1_000_000_000L);
        return String.format("13%09d", tail);
    }
}
