import React from 'react'

function Projects() {
  const projects = [
    { name: 'Project 1', description: 'A brief description of your first project goes here.' },
    { name: 'Project 2', description: 'A brief description of your second project goes here.' }
  ]

  return (
    <section id="projects" className="section">
      <h2>Projects</h2>
      {projects.map((project, index) => (
        <div key={index} className="card">
          <h3>{project.name}</h3>
          <p>{project.description}</p>
        </div>
      ))}
    </section>
  )
}

export default Projects
