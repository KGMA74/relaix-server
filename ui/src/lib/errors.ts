import { ApiError } from "../api/client";

/**
 * What an API error means, in the console's language.
 *
 * The gateway answers `{"error": {"code", "message"}}`: the code is stable, the
 * message is English and written for developers. The console leads with a
 * sentence for the person in front of it, and keeps the gateway's own words
 * underneath for whoever has to dig further.
 */
const MESSAGES: Record<string, string> = {
  // Access
  unauthorized: "Votre session a expiré ou la clé n'est plus valable. Reconnectez-vous.",
  not_signed_in: "Votre session a expiré. Reconnectez-vous.",
  invalid_credentials: "Email ou mot de passe incorrect.",
  wrong_password: "Le mot de passe actuel est incorrect.",
  insufficient_scope: "Cette clé n'a pas la permission de faire cela. Utilisez une clé complète ou connectez-vous.",
  owner_only: "Seul un propriétaire du compte peut faire cela.",
  admin_only: "Réservé à l'administration de la plateforme.",
  too_many_attempts: "Trop de tentatives. Réessayez dans quelques minutes.",

  // Sending and jobs
  no_device_available: "Aucun téléphone prêt pour l'instant. Vérifiez la flotte, ou envoyez en file pour attendre qu'un téléphone se libère.",
  already_final: "Ce message est déjà terminé : il ne peut plus être annulé.",
  invalid_priority: "La priorité est hors des limites acceptées.",
  invalid_window: "La période demandée n'est pas valable.",
  invalid_from: "La date de début n'est pas valable.",
  invalid_to: "La date de fin n'est pas valable.",
  invalid_cursor: "La page demandée n'existe plus. Actualisez la liste.",
  invalid_limit: "Le nombre de lignes demandé n'est pas valable.",

  // Fleet
  unknown_device: "Ce téléphone n'existe pas ou n'est plus dans la flotte.",
  invalid_device_id: "Ce téléphone n'existe pas ou n'est plus dans la flotte.",
  enrollment_refused: "Impossible d'ajouter un téléphone pour l'instant.",
  invalid_policy: "Ces règles ne sont pas valables.",
  automation_locked: "Cette automatisation est verrouillée : dupliquez-la pour la modifier.",
  not_configured: "Cette fonction n'est pas activée sur la passerelle.",

  // Accounts (Relaix Cloud)
  email_taken: "Cette adresse est déjà utilisée par un autre utilisateur.",
  invalid_email: "Cette adresse email n'est pas valable.",
  weak_password: "Ce mot de passe est trop faible.",
  cannot_delete_self: "Vous ne pouvez pas retirer votre propre accès.",
  invalid_role: "Ce rôle n'existe pas.",
  invalid_scopes: "Une des permissions choisies n'existe pas.",
  missing_name: "Donnez-lui un nom.",

  trial_limit: "Limite du compte d'essai atteinte. Passez au compte standard pour aller plus loin.",

  // Payments (Relaix Cloud)
  not_pending: "Ce lien n'attend plus de paiement.",
  trans_id_used: "Cet ID de transaction a déjà servi pour un autre paiement.",
  invalid_trans_id: "Cet ID de transaction n'est pas valable.",
  not_due: "Rien n'est à facturer pour l'instant.",

  // Generic
  not_found: "Introuvable : l'élément a peut-être été supprimé.",
  invalid_json: "La requête n'a pas pu être lue.",
  invalid_request: "La requête n'est pas valable.",
  internal: "La passerelle a rencontré une erreur. Réessayez dans un instant.",
};

/** Codes whose English message carries the useful detail (which field, which rule). */
const DETAIL_MATTERS = new Set(["invalid_policy", "invalid_request", "invalid_json", "weak_password", "invalid_automation", "invalid_template", "invalid_params", "trial_limit"]);

export interface Explained {
  /** The sentence to show. */
  message: string;
  /** The gateway's own code and words, for a second, quieter line. */
  detail?: string;
}

export function explainError(error: unknown): Explained {
  if (error instanceof ApiError) {
    const french = MESSAGES[error.code];
    if (!french) return { message: error.message || "La requête a échoué.", detail: error.code };
    const detail = DETAIL_MATTERS.has(error.code) && error.message ? `${error.code} · ${error.message}` : error.code;
    return { message: french, detail };
  }
  // fetch() rejects with a TypeError when the server cannot be reached at all.
  if (error instanceof TypeError) {
    return { message: "Impossible de joindre la passerelle. Vérifiez votre connexion.", detail: error.message };
  }
  if (error instanceof Error) return { message: error.message };
  return { message: String(error) };
}
