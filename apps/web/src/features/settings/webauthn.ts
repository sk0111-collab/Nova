import type {
  WebAuthnCredentialJSON,
  WebAuthnCreationOptionsJSON,
  WebAuthnLoginOptions,
  WebAuthnRegisterOptions,
  WebAuthnRequestOptionsJSON,
} from '@nova/api-client';

/**
 * Minimal WebAuthn JSON <-> DOM conversion. The API returns the standard
 * base64url JSON shape; `navigator.credentials` expects binary BufferSources.
 */

function base64urlToBytes(value: string): Uint8Array {
  const normalized = value.replace(/-/g, '+').replace(/_/g, '/');
  const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes;
}

function bytesToBase64url(value: ArrayBuffer | ArrayBufferView | null | undefined): string | null {
  if (value === null || value === undefined) {
    return null;
  }
  const bytes =
    value instanceof Uint8Array
      ? value
      : new Uint8Array(value instanceof ArrayBuffer ? value : value.buffer);
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function unwrap<T extends object>(options: T | { publicKey: T }): T {
  return 'publicKey' in options ? options.publicKey : options;
}

export function webAuthnAvailable(): boolean {
  return typeof window !== 'undefined' && typeof window.PublicKeyCredential === 'function';
}

export function toCreationOptions(
  input: WebAuthnRegisterOptions,
): PublicKeyCredentialCreationOptions {
  const options: WebAuthnCreationOptionsJSON = unwrap(input);
  return {
    ...options,
    challenge: base64urlToBytes(options.challenge),
    user: { ...options.user, id: base64urlToBytes(options.user.id) },
    attestation: options.attestation as AttestationConveyancePreference | undefined,
    authenticatorSelection: options.authenticatorSelection as
      AuthenticatorSelectionCriteria | undefined,
    excludeCredentials: options.excludeCredentials?.map((credential) => ({
      ...credential,
      id: base64urlToBytes(credential.id),
    })),
  } as PublicKeyCredentialCreationOptions;
}

export function toRequestOptions(input: WebAuthnLoginOptions): PublicKeyCredentialRequestOptions {
  const options: WebAuthnRequestOptionsJSON = unwrap(input);
  return {
    ...options,
    challenge: base64urlToBytes(options.challenge),
    allowCredentials: options.allowCredentials?.map((credential) => ({
      ...credential,
      id: base64urlToBytes(credential.id),
    })),
    userVerification: options.userVerification as UserVerificationRequirement | undefined,
  } as PublicKeyCredentialRequestOptions;
}

export async function credentialToJson(
  credential: PublicKeyCredential,
): Promise<WebAuthnCredentialJSON> {
  const response = credential.response;
  const common = {
    id: credential.id,
    rawId: bytesToBase64url(credential.rawId) ?? '',
    type: 'public-key' as const,
    response: {
      clientDataJSON: bytesToBase64url(response.clientDataJSON) ?? '',
    },
    authenticatorAttachment: credential.authenticatorAttachment,
    clientExtensionResults: credential.getClientExtensionResults() as Record<string, unknown>,
  };

  if ('attestationObject' in response) {
    const attestation = response as AuthenticatorAttestationResponse;
    const transports =
      typeof attestation.getTransports === 'function' ? attestation.getTransports() : undefined;
    return {
      ...common,
      response: {
        ...common.response,
        attestationObject: bytesToBase64url(attestation.attestationObject) ?? '',
        ...(transports === undefined ? {} : { transports: [...transports] }),
      },
    };
  }

  const assertion = response as AuthenticatorAssertionResponse;
  return {
    ...common,
    response: {
      ...common.response,
      authenticatorData: bytesToBase64url(assertion.authenticatorData) ?? '',
      signature: bytesToBase64url(assertion.signature) ?? '',
      userHandle: bytesToBase64url(assertion.userHandle),
    },
  };
}

export async function createPasskey(
  options: WebAuthnRegisterOptions,
): Promise<WebAuthnCredentialJSON> {
  const credential = await navigator.credentials.create({
    publicKey: toCreationOptions(options),
  });
  if (credential === null || !(credential instanceof PublicKeyCredential)) {
    throw new Error('Passkey registration was cancelled.');
  }
  return credentialToJson(credential);
}

export async function getPasskey(options: WebAuthnLoginOptions): Promise<WebAuthnCredentialJSON> {
  const credential = await navigator.credentials.get({
    publicKey: toRequestOptions(options),
  });
  if (credential === null || !(credential instanceof PublicKeyCredential)) {
    throw new Error('Passkey authentication was cancelled.');
  }
  return credentialToJson(credential);
}
