package com.fundanalysis.plugin.demo;

import com.fundanalysis.plugin.FundAnalysisPlugin;
import com.fundanalysis.plugin.FundAnalysisPlugin.TransactionInfo;

import java.math.BigDecimal;
import java.time.LocalDateTime;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Random;

/**
 * 演示主程序"自己手里的"流水:为每个样例案件生成一批固定的数据,由主程序经
 * {@code FundAnalysisPlugin.setTransactions} 交给插件。真实的主程序在这里换成从自己数据库里查出来的流水。
 *
 * <p>同一案件每次生成的流水都相同(随机种子取自案件标识),所以替换之后页面上的内容不变;
 * 里面混着日常消费、工资和一批深夜进出的可疑资金,页面上各个分析视图都有东西可看。
 */
final class SampleTransactions {

    private SampleTransactions() {}

    /** 样例流水截止的时刻 */
    private static final LocalDateTime END = LocalDateTime.of(2024, 3, 10, 23, 40, 0);
    /** 相邻两笔的平均间隔(分钟) */
    private static final long MEAN_GAP_MINUTES = 240;
    /** 每个样例案件的流水笔数 */
    private static final Map<String, Integer> COUNTS = Map.of(
            "AJ-2024-0311", 1366,
            "AJ-2024-0517", 742,
            "AJ-2024-0920", 318);
    /** 每个样例案件里的本方账户:{卡号, 户名};户名为空的归到「主程序提供的流水」 */
    private static final Map<String, String[][]> ACCOUNTS = Map.of(
            "AJ-2024-0311", new String[][] {
                    {"6222021503001234567", "陈志强"},
                    {"6228480456789012345", "刘美玲"},
                    {"6217003210987654321", "周建国"}},
            "AJ-2024-0517", new String[][] {
                    {"622902123456789012", "黄伟杰"},
                    {"6216611234567890123", "林晓东"}},
            "AJ-2024-0920", new String[][] {
                    {"6214831234567890123", "吴海涛"},
                    {"1101234567890123", ""}});

    private static final String[] MERCHANTS = {"美团", "京东商城", "沃尔玛", "中国石化", "滴滴出行", "拼多多", "天猫超市"};
    private static final String[] PEOPLE = {"张*芳", "李*军", "王*梅", "赵*鹏", "孙*丽", "周*敏", "吴*斌"};
    private static final String[] COMPANIES = {"深圳市恒信科技有限公司", "广州锐达贸易有限公司"};
    private static final String[] PROXIES = {"付*龙", "覃*明", "杨*华", "韦*辉", "黄*娟", "罗*军", "陆*成", "蓝*斌"};
    /** 虚拟货币跑分案里换钱的币商 */
    private static final String[] TRADERS = {"币商-阿杰", "USDT-小林", "泰达币-陈", "高通兑-黄生"};
    private static final String DEFAULT_ACCOUNT = "6222020000000000000";

    /** 案件的全部流水 */
    static List<TransactionInfo> of(FundAnalysisPlugin.CaseInfo info) {
        int count = countOf(info);
        return generate(info, count, END.minusMinutes(count * MEAN_GAP_MINUTES), 1);
    }

    /** 在案件的全部流水之后再追加 count 笔(时间在样例流水之后),用来演示主程序追加流水 */
    static List<TransactionInfo> extra(FundAnalysisPlugin.CaseInfo info, int count) {
        return generate(info, count, END.plusHours(1), 7);
    }

    /** {@link #of} 生成的流水笔数 */
    static int countOf(FundAnalysisPlugin.CaseInfo info) {
        return COUNTS.getOrDefault(info.id(), 200);
    }

    /** 案件流水里的本方户名(户名为空的账户不算):主程序的人员档案里会有这些人 */
    static List<String> owners(FundAnalysisPlugin.CaseInfo info) {
        String[][] accounts = ACCOUNTS.get(info.id());
        if (accounts == null) {
            accounts = new String[][] {{DEFAULT_ACCOUNT, "示例账户"}};
        }
        List<String> names = new ArrayList<>();
        for (String[] account : accounts) {
            if (!account[1].isEmpty()) {
                names.add(account[1]);
            }
        }
        return names;
    }

    /** 流水里出现过的个人对手户名(银行给的流水里就是脱敏的) */
    static List<String> people() {
        return List.of(PEOPLE);
    }

    private static List<TransactionInfo> generate(FundAnalysisPlugin.CaseInfo info, int count,
            LocalDateTime from, long seed) {
        String[][] accounts = ACCOUNTS.get(info.id());
        if (accounts == null) {
            accounts = new String[][] {{DEFAULT_ACCOUNT, "示例账户"}};
        }
        boolean crypto = "AJ-2024-0920".equals(info.id());
        String[] shady = crypto ? TRADERS : PROXIES;
        Random random = new Random(info.id().hashCode() * 31L + seed);
        BigDecimal[] balance = new BigDecimal[accounts.length];
        for (int i = 0; i < balance.length; i++) {
            balance[i] = BigDecimal.valueOf(3000 + random.nextInt(7000));
        }
        String prefix = info.number().isEmpty() ? info.id() : info.number();

        List<TransactionInfo> rows = new ArrayList<>(count);
        LocalDateTime time = from;
        for (int i = 0; i < count; i++) {
            // 间隔服从指数分布:有的时段密集,有的稀疏
            double gap = -Math.log(1 - random.nextDouble()) * MEAN_GAP_MINUTES;
            time = time.plusMinutes(1 + (long) gap);
            int account = random.nextInt(accounts.length);
            String own = accounts[account][0];
            String owner = accounts[account][1];
            boolean in;
            String counter;
            BigDecimal amount;
            String summary;
            String channel;
            int kind = random.nextInt(100);
            if (kind < 22) {
                in = false;
                counter = pick(random, MERCHANTS);
                amount = BigDecimal.valueOf(15 + random.nextInt(900));
                summary = "消费";
                channel = "第三方支付";
            } else if (kind < 58) {
                in = kind >= 40;
                counter = pick(random, PEOPLE);
                amount = BigDecimal.valueOf(100 + random.nextInt(7900));
                summary = "转账";
                channel = "手机银行";
            } else if (kind < 66) {
                in = true;
                counter = pick(random, COMPANIES);
                amount = BigDecimal.valueOf(6500 + random.nextInt(8500));
                summary = "工资";
                channel = "银行代发";
            } else if (kind < 96) {
                // 与案件有关的资金:深夜、带零头
                in = kind < 84;
                counter = pick(random, shady);
                amount = BigDecimal.valueOf(20000 + random.nextInt(600000), 2);
                summary = crypto ? (in ? "银行卡转入" : "转出") : (in ? "充值" : "提现");
                channel = crypto ? "数字货币交易" : "第三方支付";
            } else {
                in = random.nextBoolean();
                counter = "";
                amount = BigDecimal.valueOf(1 + random.nextInt(5000), 2); // 0.01 到 50 元
                summary = in ? "利息" : "手续费";
                channel = "";
            }
            // 交易时刻只往后挪,整批流水按时间递增,各账户的余额也顺着算
            boolean shadyFlow = kind >= 66 && kind < 96;
            if (shadyFlow) {
                time = lateNight(time, random);
            } else if (time.getHour() < 7) {
                time = time.withHour(7 + random.nextInt(14)); // 日常交易都在白天
            }
            balance[account] = in ? balance[account].add(amount) : balance[account].subtract(amount);
            rows.add(TransactionInfo.builder(time, in ? "收入" : "支出", amount)
                    .balance(balance[account])
                    .ownAccount(own).ownName(owner)
                    .counterName(counter)
                    .summary(summary).channel(channel)
                    .ref(prefix + String.format("%06d", i))
                    .build());
        }
        return rows;
    }

    /** 挪到 22 点到次日 4 点之间(可疑交易的时间特征),只会比 time 晚 */
    private static LocalDateTime lateNight(LocalDateTime time, Random random) {
        int hour = 22 + random.nextInt(6); // 22、23 点,或次日凌晨 0 到 3 点
        LocalDateTime night = time.withMinute(random.nextInt(60)).withSecond(random.nextInt(60));
        night = hour >= 24 ? night.plusDays(1).withHour(hour - 24) : night.withHour(hour);
        return night.isBefore(time) ? night.plusDays(1) : night;
    }

    private static String pick(Random random, String[] values) {
        return values[random.nextInt(values.length)];
    }
}
