// Lifetime presets for temporary servers, in minutes.
export const LIFETIMES = [60, 240, 720, 1440, 4320, 10080]

// lifetimeUnit splits minutes into the largest whole unit: [key, count]
export function lifetimeUnit(minutes) {
  if (minutes > 0 && minutes % 1440 === 0) return ['lifetimeDays', minutes / 1440]
  if (minutes > 0 && minutes % 60 === 0) return ['lifetimeHours', minutes / 60]
  return ['lifetimeMinutes', minutes]
}
