import { describe, expect, it } from "vitest";
import { formatAmount, formatBaht, toSatang } from "./money";

describe("formatBaht", () => {
  it("writes the baht sign, separators and two decimals", () => {
    expect(formatBaht(129000)).toBe("฿1,290.00");
    expect(formatBaht(0)).toBe("฿0.00");
    expect(formatBaht(5)).toBe("฿0.05");
    expect(formatBaht(99)).toBe("฿0.99");
    expect(formatBaht(100)).toBe("฿1.00");
    expect(formatBaht(123456789)).toBe("฿1,234,567.89");
    expect(formatBaht(99_999_999_999)).toBe("฿999,999,999.99");
    expect(formatBaht(100000)).toBe("฿1,000.00");
  });

  it("writes a negative amount with the sign first", () => {
    expect(formatBaht(-10000)).toBe("-฿100.00");
    expect(formatBaht(-1)).toBe("-฿0.01");
  });
});

describe("formatAmount", () => {
  it("writes an input's text: separators, no baht sign", () => {
    expect(formatAmount(129000)).toBe("1,290.00");
    expect(formatAmount(123456789)).toBe("1,234,567.89");
    expect(formatAmount(0)).toBe("0.00");
    expect(formatAmount(-10050)).toBe("-100.50");
  });
});

describe("toSatang", () => {
  it("reads whole baht, one decimal and two decimals", () => {
    expect(toSatang("1290")).toBe(129000);
    expect(toSatang("1290.5")).toBe(129050);
    expect(toSatang("1290.50")).toBe(129050);
    expect(toSatang("0.10")).toBe(10);
    expect(toSatang("0")).toBe(0);
    expect(toSatang("0.00")).toBe(0);
    expect(toSatang("007")).toBe(700);
    expect(toSatang("  12.30  ")).toBe(1230);
  });

  it("reads thousands separators between groups of three", () => {
    expect(toSatang("1,290.5")).toBe(129050);
    expect(toSatang("1,290")).toBe(129000);
    expect(toSatang("12,345,678.90")).toBe(1234567890);
  });

  it("is exact where floating-point multiplication is not", () => {
    // parseFloat(text) * 100 gives 114.99999999999999, 28.999999999999996,
    // 1998.9999999999998 and 4.35 * 100 = 434.99999999999994 for these.
    expect(toSatang("1.15")).toBe(115);
    expect(toSatang("0.29")).toBe(29);
    expect(toSatang("19.99")).toBe(1999);
    expect(toSatang("4.35")).toBe(435);
    expect(toSatang("8.2")).toBe(820);
    // 0.1 + 0.2 is 0.30000000000000004; as text the sum is just 30 satang.
    expect(toSatang("0.1")! + toSatang("0.2")!).toBe(30);
    expect(toSatang("0.30")).toBe(30);
    expect(toSatang("999999999.99")).toBe(99_999_999_999);
  });

  it("round-trips what formatAmount writes", () => {
    for (const satang of [0, 1, 10, 99, 115, 1999, 129050, 99_999_999_999]) {
      expect(toSatang(formatAmount(satang))).toBe(satang);
    }
  });

  it("refuses more than two decimals", () => {
    expect(toSatang("1290.505")).toBeUndefined();
    expect(toSatang("0.001")).toBeUndefined();
    expect(toSatang("1.100")).toBeUndefined();
  });

  it("refuses separators in the wrong places", () => {
    expect(toSatang("1,29.0")).toBeUndefined();
    expect(toSatang("1,2900")).toBeUndefined();
    expect(toSatang(",290")).toBeUndefined();
    expect(toSatang("1290,")).toBeUndefined();
    expect(toSatang("1,,290")).toBeUndefined();
    expect(toSatang("1.290,50")).toBeUndefined();
  });

  it("refuses empty text, signs, letters, an exponent and a currency sign", () => {
    for (const text of [
      "",
      "   ",
      ".",
      ".5",
      "5.",
      "abc",
      "12abc",
      "1e3",
      "฿100",
      "+5",
      "1 000",
      "NaN",
      "Infinity",
    ]) {
      expect(toSatang(text), JSON.stringify(text)).toBeUndefined();
    }
  });

  it("refuses a negative amount unless it is allowed", () => {
    expect(toSatang("-100")).toBeUndefined();
    expect(toSatang("-0.50")).toBeUndefined();
    expect(toSatang("-100", { negative: true })).toBe(-10000);
    expect(toSatang("-1,290.5", { negative: true })).toBe(-129050);
    expect(toSatang("--1", { negative: true })).toBeUndefined();
    expect(toSatang("- 1", { negative: true })).toBeUndefined();
  });

  it("refuses an amount no integer can hold exactly", () => {
    expect(toSatang("99999999999999999999")).toBeUndefined();
    expect(toSatang("9007199254740993")).toBeUndefined();
  });
});
