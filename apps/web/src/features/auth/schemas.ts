import { z } from 'zod';

export const loginSchema = z.object({
  identifier: z.string().trim().min(1, 'Enter your email or username.'),
  password: z.string().min(1, 'Enter your password.'),
});
export type LoginValues = z.infer<typeof loginSchema>;

export const registerSchema = z
  .object({
    email: z.string().trim().toLowerCase().email('Enter a valid email address.'),
    username: z
      .string()
      .trim()
      .toLowerCase()
      .min(3, 'Username must be at least 3 characters.')
      .max(30, 'Username must be at most 30 characters.')
      .regex(/^[a-z0-9_]+$/, 'Use lowercase letters, numbers, and underscores only.'),
    password: z.string().min(12, 'Use at least 12 characters.'),
    confirmPassword: z.string(),
  })
  .refine((values) => values.password === values.confirmPassword, {
    message: 'Passwords do not match.',
    path: ['confirmPassword'],
  });
export type RegisterValues = z.infer<typeof registerSchema>;

export const mfaSchema = z.object({
  code: z
    .string()
    .trim()
    .regex(/^[0-9]{6}$|^[A-Za-z0-9]{16}$/, 'Enter a 6-digit code or a recovery code.'),
});
export type MfaValues = z.infer<typeof mfaSchema>;

export const verifyEmailSchema = z.object({
  token: z.string().trim().min(1, 'A verification token is required.'),
});
export type VerifyEmailValues = z.infer<typeof verifyEmailSchema>;

export const requestResetSchema = z.object({
  email: z.string().trim().toLowerCase().email('Enter a valid email address.'),
});
export type RequestResetValues = z.infer<typeof requestResetSchema>;

export const resetPasswordSchema = z
  .object({
    token: z.string().trim().min(1, 'A reset token is required.'),
    newPassword: z.string().min(12, 'Use at least 12 characters.'),
    confirmPassword: z.string(),
  })
  .refine((values) => values.newPassword === values.confirmPassword, {
    message: 'Passwords do not match.',
    path: ['confirmPassword'],
  });
export type ResetPasswordValues = z.infer<typeof resetPasswordSchema>;
