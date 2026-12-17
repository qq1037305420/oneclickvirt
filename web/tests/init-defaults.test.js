import test from 'node:test'
import assert from 'node:assert/strict'
import { fillInitDefaults } from '../src/view/init/initDefaults.js'

const createForms = () => ({
  databaseForm: {
    type: 'mysql',
    host: '127.0.0.1',
    port: '3306',
    database: 'oneclickvirt',
    username: 'root',
    password: ''
  },
  initForm: {
    admin: {
      username: '',
      password: '',
      confirmPassword: '',
      email: ''
    }
  }
})

test('admin-step fill only completes blank admin fields', () => {
  const forms = createForms()
  forms.databaseForm.host = ''
  Object.assign(forms.initForm.admin, {
    username: 'chosen-admin',
    password: 'ChosenAdmin1!',
    confirmPassword: '',
    email: ''
  })

  fillInitDefaults({
    activeStep: 'admin',
    ...forms,
    generatePassword: () => assert.fail('password generator should not run')
  })

  assert.equal(forms.databaseForm.host, '')
  assert.deepEqual(forms.initForm.admin, {
    username: 'chosen-admin',
    password: 'ChosenAdmin1!',
    confirmPassword: 'ChosenAdmin1!',
    email: 'admin@spiritlhl.net'
  })

})

test('database-step fill completes known blanks through all later steps', () => {
  const forms = createForms()
  Object.assign(forms.databaseForm, {
    type: '',
    host: '   ',
    port: '',
    database: '',
    username: '',
    password: 'KeepDatabasePassword'
  })
  const generated = ['AdminGenerated1!']

  fillInitDefaults({
    activeStep: 'database',
    ...forms,
    recommendedDatabaseType: 'mariadb',
    generatePassword: () => generated.shift()
  })

  assert.deepEqual(forms.databaseForm, {
    type: 'mariadb',
    host: '127.0.0.1',
    port: '3306',
    database: 'oneclickvirt',
    username: 'root',
    password: 'KeepDatabasePassword'
  })
  assert.equal(forms.initForm.admin.password, 'AdminGenerated1!')
})

test('PostgreSQL recommendation uses the PostgreSQL default role', () => {
  const forms = createForms()
  Object.assign(forms.databaseForm, { type: '', port: '', username: '' })
  fillInitDefaults({
    activeStep: 'database',
    ...forms,
    recommendedDatabaseType: 'postgres',
    generatePassword: () => 'GeneratedPassword1!'
  })
  assert.equal(forms.databaseForm.username, 'postgres')
})

test('PostgreSQL recommendation fills the PostgreSQL default port', () => {
  const forms = createForms()
  Object.assign(forms.databaseForm, { type: '', port: '' })

  fillInitDefaults({
    activeStep: 'database',
    ...forms,
    recommendedDatabaseType: 'postgres',
    generatePassword: () => 'GeneratedPassword1!'
  })

  assert.equal(forms.databaseForm.type, 'postgres')
  assert.equal(forms.databaseForm.port, '5432')
})

test('an existing confirmation fills only its blank password partner', () => {
  const forms = createForms()
  Object.assign(forms.initForm.admin, {
    username: 'existing-user',
    password: '',
    confirmPassword: 'ExistingConfirmation1!',
    email: 'user@example.com'
  })

  fillInitDefaults({
    activeStep: 'admin',
    ...forms,
    generatePassword: () => assert.fail('password generator should not run')
  })

  assert.equal(forms.initForm.admin.password, 'ExistingConfirmation1!')
  assert.equal(forms.initForm.admin.confirmPassword, 'ExistingConfirmation1!')
})

test('filled values, including mismatched passwords, are never overwritten', () => {
  const forms = createForms()
  Object.assign(forms.initForm.admin, {
    username: 'existing-user',
    password: 'FirstPassword1!',
    confirmPassword: 'DifferentPassword1!',
    email: 'user@example.com'
  })

  const changed = fillInitDefaults({
    activeStep: 'admin',
    ...forms,
    generatePassword: () => assert.fail('password generator should not run')
  })

  assert.equal(changed, false)
  assert.equal(forms.initForm.admin.password, 'FirstPassword1!')
  assert.equal(forms.initForm.admin.confirmPassword, 'DifferentPassword1!')
})

test('unknown steps fail explicitly without mutating any form', () => {
  const forms = createForms()
  const before = JSON.parse(JSON.stringify(forms))

  assert.throws(() => fillInitDefaults({
    activeStep: 'unknown',
    ...forms,
    generatePassword: () => 'UnusedPassword1!'
  }), /Unknown initialization step/)
  assert.deepEqual(forms, before)
})
