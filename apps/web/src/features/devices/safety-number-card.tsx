'use client';

import { QRCodeSVG } from 'qrcode.react';

/**
 * Shared Section 11.8 presentation: the decimal number, its QR encoding, and
 * the local-only verification flag. No key material is rendered or uploaded.
 */
export function SafetyNumberCard({
  number,
  verified = false,
  onVerify,
  title = 'Safety number',
}: {
  number: string;
  verified?: boolean | undefined;
  onVerify?: (() => void) | undefined;
  title?: string | undefined;
}) {
  return (
    <section className="safety-card" aria-label={title}>
      <h2 className="safety-card-title">{title}</h2>
      <code className="safety-number" data-testid="safety-number">
        {number}
      </code>
      <div className="safety-qr">
        <QRCodeSVG
          value={number}
          size={160}
          level="M"
          marginSize={2}
          title="Safety number QR code"
          aria-label="Safety number QR code"
        />
      </div>
      {verified ? (
        <p className="safety-verified" role="status">
          Verified
        </p>
      ) : onVerify ? (
        <button className="btn" type="button" onClick={onVerify}>
          Mark as verified
        </button>
      ) : null}
    </section>
  );
}
