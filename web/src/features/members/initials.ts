/**
 * The initials of a device's name for its avatar: the first letter of its
 * first two words, so "alice@laptop" reads "AL" and "山田 太郎" reads "山太".
 */
export function initials(name: string): string {
  const words = name.split(/[\s@._-]+/u).filter((word) => word !== "");
  const letters = words.slice(0, 2).map((word) => Array.from(word)[0] ?? "");
  return letters.join("").toUpperCase();
}
