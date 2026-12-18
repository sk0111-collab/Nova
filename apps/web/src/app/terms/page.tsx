import type { Metadata } from 'next';
import Link from 'next/link';

export const metadata: Metadata = {
  title: 'Terms of Service - Nova',
  description: 'Terms for using the Nova service.',
};

const sections = [
  {
    title: 'Service',
    body: 'Nova provides messaging and social features. This MVP is provided as-is and may change during development and early deployment.',
  },
  {
    title: 'Accounts',
    body: 'You are responsible for your account credentials and for activity performed through your authenticated sessions/devices. You must provide accurate registration information and keep your account secure.',
  },
  {
    title: 'Acceptable use',
    body: 'Do not use Nova to break the law, abuse others, attempt unauthorized access, disrupt service, or distribute malware/spam. Operators may suspend or remove accounts/content for abuse, security, or legal reasons.',
  },
  {
    title: 'Content and encryption',
    body: 'You retain rights to content you submit. You grant Nova the limited rights needed to host and deliver that content. Encrypted messages are delivered as ciphertext; you are responsible for maintaining access to your devices/keys.',
  },
  {
    title: 'Termination',
    body: 'You may stop using Nova and delete your account in settings. We may suspend or terminate access for violations, security risks, or legal compliance. This stub is not legal advice and requires counsel review before launch.',
  },
];

export default function TermsPage() {
  return (
    <main className="legal-page">
      <article className="card legal-card">
        <p className="legal-eyebrow">Nova legal</p>
        <h1>Terms of Service</h1>
        <p className="settings-lede">
          Last updated: 2026-12-18. This is an MVP terms stub and should be reviewed by counsel
          before public launch.
        </p>
        {sections.map((section) => (
          <section key={section.title} className="legal-section">
            <h2>{section.title}</h2>
            <p>{section.body}</p>
          </section>
        ))}
        <p className="legal-footer">
          <Link href="/privacy">Privacy Policy</Link> · <Link href="/login">Sign in</Link>
        </p>
      </article>
    </main>
  );
}
