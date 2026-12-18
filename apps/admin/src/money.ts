// Money is integer satang (100 satang = 1 baht) everywhere in the app. A baht
// amount the user types is turned into satang by reading its digits as text:
// a floating-point multiplication would turn 1.15 into 114.99999999999999.

// The API accepts 0 to 99,999,999,999 satang for a price and for a cost, and
// the same, in either direction, for a price difference.
export const maxSatang = 99_999_999_999;

const amountPattern = /^(-?)(\d{1,3}(?:,\d{3})+|\d+)(?:\.(\d{1,2}))?$/;

// `฿1,290.00`: the Thai baht sign, thousands separators and two decimals, in
// en-US digits whatever the browser's locale is. A negative amount is `-฿1.00`.
export function formatBaht(satang: number): string {
  return `${satang < 0 ? "-" : ""}฿${groupDigits(satang)}`;
}

// `1,290.00` without the sign.
function groupDigits(satang: number): string {
  const abs = Math.abs(satang);
  const baht = Math.trunc(abs / 100)
    .toString()
    .replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${baht}.${(abs % 100).toString().padStart(2, "0")}`;
}

// `1,290.00`: an amount as an input holds it, with separators and without the
// baht sign (`toSatang` reads it back).
export function formatAmount(satang: number): string {
  return `${satang < 0 ? "-" : ""}${groupDigits(satang)}`;
}

// Reads a baht amount with at most two decimals and optional thousands
// separators (`1290`, `1,290.5`, `0.10`) as integer satang. Anything else is
// `undefined`: no more than two decimals, separators only between groups of
// three, no exponent, no currency sign, no empty text. A minus sign is
// accepted only when `negative` is set (a price difference).
export function toSatang(
  text: string,
  { negative = false }: { negative?: boolean } = {},
): number | undefined {
  const match = amountPattern.exec(text.trim());
  if (!match) {
    return undefined;
  }
  const [, sign = "", whole = "", fraction = ""] = match;
  if (sign === "-" && !negative) {
    return undefined;
  }
  const digits = `${whole.replace(/,/g, "")}${fraction.padEnd(2, "0")}`;
  // More digits than a safe integer holds: far past what the API accepts.
  if (digits.replace(/^0+/, "").length > 15) {
    return undefined;
  }
  const satang = Number(digits);
  return sign === "-" ? -satang : satang;
}
