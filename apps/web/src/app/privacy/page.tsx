import type { Metadata } from 'next';
import Link from 'next/link';

export const metadata: Metadata = {
  title: 'Privacy Policy - Nova',
  description: 'How Nova handles account, social, and encrypted messaging data.',
};

const sections = [
  {
    title: 'What we store',
    body: 'Nova stores account data (username, email, profile, settings), device/session records, social content you choose to post, and encrypted message envelopes/metadata needed to deliver messages. Message contents are stored as ciphertext envelopes; Nova does not store private message plaintext.',
  },
  {
    title: 'How we use data',
    body: 'We use data to authenticate you, deliver messages and notifications, enforce safety/rate limits, prevent abuse, and operate core product features. Operational logs and metrics are used for reliability and security.',
  },
  {
    title: 'Sharing',
    body: 'Nova does not sell personal data. Data is shared only with infrastructure providers required to run the service (hosting, storage, push delivery) and when required by law.',
  },
  {
    title: 'Retention and deletion',
    body: 'You can delete your account from Settings > Account & data. Account deletion is soft-deleted immediately, sessions/devices are revoked, and account data is scheduled for hard deletion after the retention period described in the product spec/runbooks.',
  },
  {
    title: 'Your choices',
    body: 'You can update profile/privacy settings, manage devices/sessions, export available account data, and request account deletion. For questions, contact the operator of this Nova deployment.',
  },
];

export default function PrivacyPage() {
  return (
    <main className="legal-page">
      <article className="card legal-card">
        <p className="legal-eyebrow">Nova legal</p>
        <h1>Privacy Policy</h1>
        <p className="settings-lede">
          Last updated: 2026-12-18. This is an MVP policy stub and should be reviewed by counsel
          before public launch.
        </p>
        {sections.map((section) => (
          <section key={section.title} className="legal-section">
            <h2>{section.title}</h2>
            <p>{section.body}</p>
          </section>
        ))}
        <p className="legal-footer">
          <Link href="/terms">Terms of Service</Link> · <Link href="/login">Sign in</Link>
        </p>
      </article>
    </main>
  );
}
