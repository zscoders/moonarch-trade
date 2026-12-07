export const decimal = new Intl.NumberFormat("en-US", { maximumFractionDigits: 3 });
export const usdc = new Intl.NumberFormat("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 3 });
export const marketCap = new Intl.NumberFormat("en-US", {
  style: "currency", currency: "USD", notation: "compact", maximumFractionDigits: 2,
});

// Pass base units as a decimal string so large token balances keep their precision.
export function displayUnits(raw: string, decimals: number, format = decimal) {
  return format.format(`${raw}e-${decimals}` as Intl.StringNumericLiteral);
}
