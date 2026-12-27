import type { Device } from "../api/types";

/** Under this, unplugged, a phone is used only when no other can send (hub.Options.LowBattery). */
export const LOW_BATTERY = 15;
/** At this, unplugged, it stops (hub.Options.StopBattery). */
export const STOP_BATTERY = 5;

export const batteryLow = (d: Device) => !!d.health && !d.health.isCharging && d.health.batteryLevel < LOW_BATTERY;

export interface Blocker {
  /** Why, in a few words. */
  short: string;
  /** What to do about it, in a sentence. */
  fix: string;
}

const BLOCKERS: Record<NonNullable<Device["notReadyReason"]>, Blocker> = {
  battery: { short: "Batterie presque vide", fix: `À ${STOP_BATTERY}\u00a0% ou moins, il n'envoie plus. Branchez-le : il reprend aussitôt.` },
  sim: { short: "Aucune SIM utilisable", fix: "Vérifiez que la SIM est bien insérée et déverrouillée." },
  permissions: { short: "Autorisation SMS manquante", fix: "Ouvrez Relaix sur le téléphone et accordez l'autorisation." },
  signal: { short: "Pas de réseau", fix: "Déplacez-le là où il capte." },
  no_health: { short: "Connexion en cours", fix: "Son état arrive dans quelques secondes." },
  silent: { short: "Il ne répond plus", fix: "Sa connexion est sans doute coupée. Ouvrez Relaix sur le téléphone." },
  busy: { short: "Saturé", fix: "Il reprend dès qu'il a rattrapé son retard." },
  failures: { short: "À l'écart après des échecs", fix: "Vérifiez son crédit et son réseau." },
};

/** Why a connected phone takes no message, as the gateway says it. */
export function blockerOf(d: Device): Blocker | undefined {
  return d.notReadyReason ? BLOCKERS[d.notReadyReason] : undefined;
}
