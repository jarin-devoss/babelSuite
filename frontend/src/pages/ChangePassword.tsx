import type { ChangeEvent, FormEvent } from 'react'
import { useState } from 'react'
import { FaEye, FaEyeSlash } from 'react-icons/fa6'
import { Link, useNavigate } from 'react-router-dom'
import AuthField from '../components/AuthField'
import AuthLayout from '../components/AuthLayout'
import { ApiError, changePassword, currentSession, getSession, saveSession, signOut } from '../lib/api'

export default function ChangePassword() {
  const navigate = useNavigate()
  const required = Boolean(getSession()?.passwordChangeRequired)
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [show, setShow] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setError('')
    setLoading(true)
    try {
      await changePassword(current, next)
      saveSession(await currentSession())
      navigate('/', { replace: true })
    } catch (reason) {
      setError(reason instanceof ApiError ? reason.message : 'Something went wrong. Please try again.')
      setLoading(false)
    }
  }

  const type = show ? 'text' : 'password'
  const toggle = (
    <button
      type='button'
      className='auth-field__toggle'
      onClick={() => setShow((value) => !value)}
      aria-label={show ? 'Hide password' : 'Show password'}
    >
      {show ? <FaEyeSlash /> : <FaEye />}
    </button>
  )

  return (
    <AuthLayout
      title={required ? 'Choose your own password' : 'Change password'}
      subtitle={required
        ? 'This account still has the password the server generated. Replace it to continue.'
        : 'Admin passwords need at least 12 characters, with upper and lower case and a number.'}
      footer={required
        ? <Link to='/sign-in' onClick={() => void signOut()}>Sign out</Link>
        : <Link to='/'>Back</Link>}
    >
      {error && <div className='auth-message auth-message--error'>{error}</div>}
      <form className='auth-form' onSubmit={submit}>
        <AuthField
          label='Current Password'
          type={type}
          value={current}
          autoComplete='current-password'
          onChange={(event: ChangeEvent<HTMLInputElement>) => setCurrent(event.target.value)}
          trailing={toggle}
        />
        <AuthField
          label='New Password'
          type={type}
          value={next}
          autoComplete='new-password'
          onChange={(event: ChangeEvent<HTMLInputElement>) => setNext(event.target.value)}
        />
        <button className='auth-submit' type='submit' disabled={loading || !current || !next}>
          {loading ? 'Saving...' : 'Change Password'}
        </button>
      </form>
    </AuthLayout>
  )
}
