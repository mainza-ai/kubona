"""Phase 1, 3, 4 & 5 Publication Completeness Synthesizers.

Generates:
  - Appendix B: Experiment Datasheet (compact per-job provenance table covering
    seed, shots, gate lines/2Q count, usage, cost, circuit_sha256, counts_sha256)
  - Raw vs. Mitigated (ZNE) & Uncertainty Summary table (Phase 4)
  - Data and Code Availability section with supplement/ bundle map & replay info
  - Scholarly Declarations (Affiliations, Corresponding Author, License, COI,
    Funding, Acknowledgements, and in-paper CRediT Author Contributions)
  - Canonical method & benchmark BibTeX reference catalog (>= 12 entries)

Verification-v1 invariant: every printed numerical value originates directly from
the settled campaign rows passed in; declarations contain no fabricated numbers.
"""

from __future__ import annotations

import re
from typing import Any, Dict, List, Optional, Tuple

from manuscript_sections import extract_anchor_energy, fmt_num, latex_escape, short_job_id


# Canonical method & benchmark bibliography (Phase 5: expands from 3 to 12 entries)
CANONICAL_METHOD_REFERENCES: Dict[str, str] = {
    "Peruzzo2014": (
        "@article{Peruzzo2014,\n"
        "  author = {Peruzzo, Alberto and McClean, Jarrod and Shadbolt, Peter and Yung, Man-Hong and Zhou, Xiao-Qi and Love, Peter J. and Aspuru-Guzik, Al\\'an and O'Brien, Jeremy L.},\n"
        "  title = {A variational eigenvalue solver on a photonic quantum processor},\n"
        "  journal = {Nature Communications},\n"
        "  volume = {5},\n"
        "  pages = {4213},\n"
        "  year = {2014},\n"
        "  doi = {10.1038/ncomms5213}\n"
        "}"
    ),
    "Kandala2017": (
        "@article{Kandala2017,\n"
        "  author = {Kandala, Abhinav and Mezzacapo, Antonio and Temme, Kristan and Takita, Maika and Brink, Markus and Chow, Jerry M. and Gambetta, Jay M.},\n"
        "  title = {Hardware-efficient variational quantum eigensolver for small molecules and quantum magnets},\n"
        "  journal = {Nature},\n"
        "  volume = {549},\n"
        "  pages = {242--246},\n"
        "  year = {2017},\n"
        "  doi = {10.1038/nature23879}\n"
        "}"
    ),
    "Kim2023": (
        "@article{Kim2023,\n"
        "  author = {Kim, Youngseok and Eddins, Andrew and Anand, Sajant and Wei, Ken Xuan and van den Berg, Ewout and Rosenblatt, Sami and Nayfeh, Hasan and Wu, Yantao and Zaletel, Michael and Temme, Kristan and Kandala, Abhinav},\n"
        "  title = {Evidence for the utility of quantum computing before fault tolerance},\n"
        "  journal = {Nature},\n"
        "  volume = {618},\n"
        "  pages = {500--505},\n"
        "  year = {2023},\n"
        "  doi = {10.1038/s41586-023-06096-3}\n"
        "}"
    ),
    "Sun2018PySCF": (
        "@article{Sun2018PySCF,\n"
        "  author = {Sun, Qiming and Berkelbach, Timothy C. and Blunt, Nick S. and Booth, George H. and Guo, Sheng and Li, Zhendong and Liu, Junzi and McClain, James D. and Sayfutyarova, Elvira R. and Sharma, Sandeep and Wouters, Sebastian and Chan, Garnet Kin-Lic},\n"
        "  title = {{PySCF}: the {Python}-based simulations of chemistry framework},\n"
        "  journal = {WIREs Computational Molecular Science},\n"
        "  volume = {8},\n"
        "  pages = {e1340},\n"
        "  year = {2018},\n"
        "  doi = {10.1002/wcms.1340}\n"
        "}"
    ),
    "White1992DMRG": (
        "@article{White1992DMRG,\n"
        "  author = {White, Steven R.},\n"
        "  title = {Density matrix formulation for quantum renormalization groups},\n"
        "  journal = {Physical Review Letters},\n"
        "  volume = {69},\n"
        "  pages = {2863--2866},\n"
        "  year = {1992},\n"
        "  doi = {10.1103/PhysRevLett.69.2863}\n"
        "}"
    ),
    "OMalley2016": (
        "@article{OMalley2016,\n"
        "  author = {O'Malley, P. J. J. and Babbush, R. and Kivlichan, I. D. and Romero, J. and McClean, J. R. and Barends, R. and Kelly, J. and Roushan, P. and Tranter, A. and Ding, N. and others},\n"
        "  title = {Scalable Quantum Simulation of Molecular Energies},\n"
        "  journal = {Physical Review X},\n"
        "  volume = {6},\n"
        "  pages = {031007},\n"
        "  year = {2016},\n"
        "  doi = {10.1103/PhysRevX.6.031007}\n"
        "}"
    ),
    "Bravyi2024": (
        "@article{Bravyi2024,\n"
        "  author = {Bravyi, Sergey and Cross, Andrew W. and Gambetta, Jay M. and Maslov, Dmitri and Rall, Patrick and Yoder, Theodore J.},\n"
        "  title = {High-threshold and low-overhead fault-tolerant quantum memory},\n"
        "  journal = {Nature},\n"
        "  volume = {627},\n"
        "  pages = {778--782},\n"
        "  year = {2024},\n"
        "  doi = {10.1038/s41586-024-07107-7}\n"
        "}"
    ),
    "Baell2010PAINS": (
        "@article{Baell2010PAINS,\n"
        "  author = {Baell, Jonathan B. and Holloway, Georgina A.},\n"
        "  title = {New Substructure Filters for Removal of Pan Assay Interference Compounds (PAINS) from Screening Libraries},\n"
        "  journal = {Journal of Medicinal Chemistry},\n"
        "  volume = {53},\n"
        "  pages = {2719--2740},\n"
        "  year = {2010},\n"
        "  doi = {10.1021/jm901137j}\n"
        "}"
    ),
    "Temme2017ZNE": (
        "@article{Temme2017ZNE,\n"
        "  author = {Temme, Kristan and Bravyi, Sergey and Gambetta, Jay M.},\n"
        "  title = {Error Mitigation for Short-Depth Quantum Circuits},\n"
        "  journal = {Physical Review Letters},\n"
        "  volume = {119},\n"
        "  pages = {180509},\n"
        "  year = {2017},\n"
        "  doi = {10.1103/PhysRevLett.119.180509}\n"
        "}"
    ),
    "Li2017ZNE": (
        "@article{Li2017ZNE,\n"
        "  author = {Li, Ying and Benjamin, Simon C.},\n"
        "  title = {Efficient Variational Quantum Simulator Incorporating Active Error Minimization},\n"
        "  journal = {Physical Review X},\n"
        "  volume = {7},\n"
        "  pages = {021050},\n"
        "  year = {2017},\n"
        "  doi = {10.1103/PhysRevX.7.021050}\n"
        "}"
    ),
    "Farhi2014QAOA": (
        "@misc{Farhi2014QAOA,\n"
        "  author = {Farhi, Edward and Goldstone, Jeffrey and Gutmann, Sam},\n"
        "  title = {A Quantum Approximate Optimization Algorithm},\n"
        "  year = {2014},\n"
        "  doi = {10.48550/arXiv.1411.4028}\n"
        "}"
    ),
    "Zurek1985KibbleZurek": (
        "@article{Zurek1985KibbleZurek,\n"
        "  author = {Zurek, Wojciech H.},\n"
        "  title = {Cosmological experiments in superfluid helium?},\n"
        "  journal = {Nature},\n"
        "  year = {1985},\n"
        "  doi = {10.1038/317505a0}\n"
        "}"
    ),
    "Kandala2019": (
        "@article{Kandala2019,\n"
        "  author = {Kandala, Abhinav and Temme, Kristan and C\\'orcoles, Antonio D. and Mezzacapo, Antonio and Chow, Jerry M. and Gambetta, Jay M.},\n"
        "  title = {Error mitigation extends the computational reach of a noisy quantum processor},\n"
        "  journal = {Nature},\n"
        "  year = {2019},\n"
        "  doi = {10.1038/s41586-019-1040-7}\n"
        "}"
    ),
    "Harrigan2021": (
        "@article{Harrigan2021,\n"
        "  author = {Harrigan, Matthew P. and Sung, Kevin J. and Neeley, Matthew and Satzinger, Kevin J. and Arute, Frank and Arya, Kunal and Atalaya, Juan and Bardin, Joseph C. and Barends, Rami and Boixo, Sergio and others},\n"
        "  title = {Quantum approximate optimization of non-planar graph problems on a planar superconducting processor},\n"
        "  journal = {Nature Physics},\n"
        "  year = {2021},\n"
        "  doi = {10.1038/s41567-020-01105-y}\n"
        "}"
    ),
    "Zhou2020QAOA": (
        "@article{Zhou2020QAOA,\n"
        "  author = {Zhou, Leo and Wang, Sheng-Tao and Choi, Soonwon and Pichler, Hannes and Lukin, Mikhail D.},\n"
        "  title = {Quantum Approximate Optimization Algorithm: Performance, Mechanism, and Implementation on Near-Term Devices},\n"
        "  journal = {Physical Review X},\n"
        "  year = {2020},\n"
        "  doi = {10.1103/PhysRevX.10.021067}\n"
        "}"
    ),
    "Pfeuty1970": (
        "@article{Pfeuty1970,\n"
        "  author = {Pfeuty, Pierre},\n"
        "  title = {The one-dimensional {Ising} model with a transverse field},\n"
        "  journal = {Annals of Physics},\n"
        "  year = {1970},\n"
        "  doi = {10.1016/0003-4916(70)90270-8}\n"
        "}"
    ),
    "Steane1996": (
        "@article{Steane1996,\n"
        "  author = {Steane, Andrew M.},\n"
        "  title = {Error Correcting Codes in Quantum Theory},\n"
        "  journal = {Physical Review Letters},\n"
        "  volume = {77},\n"
        "  pages = {793--797},\n"
        "  year = {1996},\n"
        "  doi = {10.1103/PhysRevLett.77.793}\n"
        "}"
    ),
    "BravyiKitaev2005": (
        "@article{BravyiKitaev2005,\n"
        "  author = {Bravyi, Sergey and Kitaev, Alexei},\n"
        "  title = {Universal quantum computation with ideal {Clifford} gates and noisy ancillas},\n"
        "  journal = {Physical Review A},\n"
        "  volume = {71},\n"
        "  pages = {022316},\n"
        "  year = {2005},\n"
        "  doi = {10.1103/PhysRevA.71.022316}\n"
        "}"
    ),
    "Gidney2021Stim": (
        "@article{Gidney2021Stim,\n"
        "  author = {Gidney, Craig},\n"
        "  title = {{Stim}: a fast stabilizer circuit simulator},\n"
        "  journal = {Quantum},\n"
        "  volume = {5},\n"
        "  pages = {497},\n"
        "  year = {2021},\n"
        "  doi = {10.22331/q-2021-07-06-497}\n"
        "}"
    ),
    "Huangfu2018HiGHS": (
        "@article{Huangfu2018HiGHS,\n"
        "  author = {Huangfu, Qi and Hall, J. A. Julian},\n"
        "  title = {Parallelizing the dual revised simplex method},\n"
        "  journal = {Mathematical Programming Computation},\n"
        "  volume = {10},\n"
        "  pages = {119--142},\n"
        "  year = {2018},\n"
        "  doi = {10.1007/s12532-017-0130-5}\n"
        "}"
    ),
    "JavadiAbhari2024Qiskit": (
        "@misc{JavadiAbhari2024Qiskit,\n"
        "  author = {Javadi-Abhari, Ali and Treinish, Matthew and Krsulich, Kevin and Wood, Christopher J. and Lishman, Jake and Gacon, Julien and Martiel, Simon and Nation, Paul D. and Bishop, Lev S. and Cross, Andrew W. and Johnson, Blake R. and Gambetta, Jay M.},\n"
        "  title = {Quantum computing with {Qiskit}},\n"
        "  year = {2024},\n"
        "  doi = {10.48550/arXiv.2405.08810}\n"
        "}"
    ),
    "Czarnik2021CDR": (
        "@article{Czarnik2021CDR,\n"
        "  author = {Czarnik, Piotr and Arrasmith, Andrew and Coles, Patrick J. and Cincio, Lukasz},\n"
        "  title = {Error mitigation with Clifford quantum-circuit data},\n"
        "  journal = {Quantum},\n"
        "  volume = {5},\n"
        "  pages = {592},\n"
        "  year = {2021},\n"
        "  doi = {10.22331/q-2021-11-26-592}\n"
        "}"
    ),
    "BonetMonroig2018": (
        "@article{BonetMonroig2018,\n"
        "  author = {Bonet-Monroig, Xavier and Sagastizabal, Ramiro and Singh, M. and O'Brien, Thomas E.},\n"
        "  title = {Low-cost error mitigation by symmetry verification},\n"
        "  journal = {Physical Review A},\n"
        "  volume = {98},\n"
        "  pages = {062339},\n"
        "  year = {2018},\n"
        "  doi = {10.1103/PhysRevA.98.062339}\n"
        "}"
    ),
    "Huggins2021VD": (
        "@article{Huggins2021VD,\n"
        "  author = {Huggins, William J. and McArdle, Sam and O'Brien, Thomas E. and Lee, Joonho and Rubin, Nicholas C. and Boixo, Sergio and Whaley, K. Birgitta and Babbush, Ryan and McClean, Jarrod R.},\n"
        "  title = {Virtual Distillation for Quantum Error Mitigation},\n"
        "  journal = {Physical Review X},\n"
        "  volume = {11},\n"
        "  pages = {041036},\n"
        "  year = {2021},\n"
        "  doi = {10.1103/PhysRevX.11.041036}\n"
        "}"
    ),
    "Koczor2021VD": (
        "@article{Koczor2021VD,\n"
        "  author = {Koczor, B\\'alint},\n"
        "  title = {Exponential Error Suppression for Near-Term Quantum Devices},\n"
        "  journal = {Physical Review X},\n"
        "  volume = {11},\n"
        "  pages = {031057},\n"
        "  year = {2021},\n"
        "  doi = {10.1103/PhysRevX.11.031057}\n"
        "}"
    ),
    "OBrien2021EV": (
        "@article{OBrien2021EV,\n"
        "  author = {O'Brien, Thomas E. and Polla, Stefano and Rubin, Nicholas C. and Huggins, William J. and McArdle, Sam and Boixo, Sergio and McClean, Jarrod R. and Babbush, Ryan},\n"
        "  title = {Error Mitigation via Verified Phase Estimation},\n"
        "  journal = {PRX Quantum},\n"
        "  volume = {2},\n"
        "  pages = {020317},\n"
        "  year = {2021},\n"
        "  doi = {10.1103/PRXQuantum.2.020317}\n"
        "}"
    ),
    "vandenBerg2023PEC": (
        "@article{vandenBerg2023PEC,\n"
        "  author = {van den Berg, Ewout and Minev, Zlatko K. and Kandala, Abhinav and Temme, Kristan},\n"
        "  title = {Probabilistic error cancellation with sparse Pauli-Lindblad models on noisy quantum processors},\n"
        "  journal = {Nature Physics},\n"
        "  year = {2023},\n"
        "  doi = {10.1038/s41567-023-02042-2}\n"
        "}"
    ),
    "RobledoMoreno2024SQD": (
        "@article{RobledoMoreno2024SQD,\n"
        "  author = {Robledo-Moreno, Javier and Motta, Mario and Haas, Holger and Javadi-Abhari, Ali and Jurcevic, Petar and Kirby, William and Martiel, Simon and Sharma, Kunal and Sharma, Sandeep and Shirakawa, Tomonori and others},\n"
        "  title = {Chemistry Beyond Exact Solutions on a Quantum-Centric Supercomputer},\n"
        "  journal = {Science Advances},\n"
        "  year = {2025},\n"
        "  doi = {10.1126/sciadv.adu9991}\n"
        "}"
    ),
    "Nation2021M3": (
        "@article{Nation2021M3,\n"
        "  author = {Nation, Paul D. and Kang, Hwajung and Sundaresan, Neereja and Gambetta, Jay M.},\n"
        "  title = {Scalable Mitigation of Measurement Errors on Quantum Computers},\n"
        "  journal = {PRX Quantum},\n"
        "  year = {2021},\n"
        "  doi = {10.1103/PRXQuantum.2.040326}\n"
        "}"
    ),
    "Lowe2021vnCDR": (
        "@article{Lowe2021vnCDR,\n"
        "  author = {Lowe, Angus and Gordon, Max Hunter and Czarnik, Piotr and Arrasmith, Andrew and Coles, Patrick J. and Cincio, Lukasz},\n"
        "  title = {Unified approach to data-driven quantum error mitigation},\n"
        "  journal = {Physical Review Research},\n"
        "  year = {2021},\n"
        "  doi = {10.1103/PhysRevResearch.3.033098}\n"
        "}"
    ),
    "McClean2017QSE": (
        "@article{McClean2017QSE,\n"
        "  author = {McClean, Jarrod R. and Kimchi-Schwartz, Mollie E. and Carter, Jonathan and de Jong, Wibe A.},\n"
        "  title = {Hybrid quantum-classical hierarchy for mitigation of decoherence and determination of excited states},\n"
        "  journal = {Physical Review A},\n"
        "  year = {2017},\n"
        "  doi = {10.1103/PhysRevA.95.042308}\n"
        "}"
    ),
}

# Structured metadata for canonical campaign-matched citation auto-seeding (G5)
CANONICAL_CITATION_METADATA: Dict[str, Dict[str, str]] = {
    "Peruzzo2014": {"key": "Peruzzo2014", "title": "A variational eigenvalue solver on a photonic quantum processor", "authors": "Peruzzo et al.", "year": "2014", "doi": "10.1038/ncomms5213"},
    "OMalley2016": {"key": "OMalley2016", "title": "Scalable Quantum Simulation of Molecular Energies", "authors": "O'Malley et al.", "year": "2016", "doi": "10.1103/PhysRevX.6.031007"},
    "Kandala2017": {"key": "Kandala2017", "title": "Hardware-efficient variational quantum eigensolver for small molecules and quantum magnets", "authors": "Kandala et al.", "year": "2017", "doi": "10.1038/nature23879"},
    "Kandala2019": {"key": "Kandala2019", "title": "Error mitigation extends the computational reach of a noisy quantum processor", "authors": "Kandala et al.", "year": "2019", "doi": "10.1038/s41586-019-1040-7"},
    "Sun2018PySCF": {"key": "Sun2018PySCF", "title": "PySCF: the Python-based simulations of chemistry framework", "authors": "Sun et al.", "year": "2018", "doi": "10.1002/wcms.1340"},
    "Zhou2020QAOA": {"key": "Zhou2020QAOA", "title": "Quantum Approximate Optimization Algorithm: Performance, Mechanism, and Implementation on Near-Term Devices", "authors": "Zhou et al.", "year": "2020", "doi": "10.1103/PhysRevX.10.021067"},
    "Harrigan2021": {"key": "Harrigan2021", "title": "Quantum approximate optimization of non-planar graph problems on a planar superconducting processor", "authors": "Harrigan et al.", "year": "2021", "doi": "10.1038/s41567-020-01105-y"},
    "Pfeuty1970": {"key": "Pfeuty1970", "title": "The one-dimensional Ising model with a transverse field", "authors": "Pfeuty", "year": "1970", "doi": "10.1016/0003-4916(70)90270-8"},
    "Kim2023": {"key": "Kim2023", "title": "Evidence for the utility of quantum computing before fault tolerance", "authors": "Kim et al.", "year": "2023", "doi": "10.1038/s41586-023-06096-3"},
    "Steane1996": {"key": "Steane1996", "title": "Error Correcting Codes in Quantum Theory", "authors": "Steane", "year": "1996", "doi": "10.1103/PhysRevLett.77.793"},
    "BravyiKitaev2005": {"key": "BravyiKitaev2005", "title": "Universal quantum computation with ideal Clifford gates and noisy ancillas", "authors": "Bravyi, Kitaev", "year": "2005", "doi": "10.1103/PhysRevA.71.022316"},
    "Czarnik2021CDR": {"key": "Czarnik2021CDR", "title": "Error mitigation with Clifford quantum-circuit data", "authors": "Czarnik et al.", "year": "2021", "doi": "10.22331/q-2021-11-26-592"},
    "BonetMonroig2018": {"key": "BonetMonroig2018", "title": "Low-cost error mitigation by symmetry verification", "authors": "Bonet-Monroig et al.", "year": "2018", "doi": "10.1103/PhysRevA.98.062339"},
    "Huggins2021VD": {"key": "Huggins2021VD", "title": "Virtual Distillation for Quantum Error Mitigation", "authors": "Huggins et al.", "year": "2021", "doi": "10.1103/PhysRevX.11.041036"},
    "Koczor2021VD": {"key": "Koczor2021VD", "title": "Exponential Error Suppression for Near-Term Quantum Devices", "authors": "Koczor", "year": "2021", "doi": "10.1103/PhysRevX.11.031057"},
    "OBrien2021EV": {"key": "OBrien2021EV", "title": "Error Mitigation via Verified Phase Estimation", "authors": "O'Brien et al.", "year": "2021", "doi": "10.1103/PRXQuantum.2.020317"},
    "vandenBerg2023PEC": {"key": "vandenBerg2023PEC", "title": "Probabilistic error cancellation with sparse Pauli-Lindblad models on noisy quantum processors", "authors": "van den Berg et al.", "year": "2023", "doi": "10.1038/s41567-023-02042-2"},
    "RobledoMoreno2024SQD": {"key": "RobledoMoreno2024SQD", "title": "Chemistry Beyond Exact Solutions on a Quantum-Centric Supercomputer", "authors": "Robledo-Moreno et al.", "year": "2025", "doi": "10.1126/sciadv.adu9991"},
    "Nation2021M3": {"key": "Nation2021M3", "title": "Scalable Mitigation of Measurement Errors on Quantum Computers", "authors": "Nation et al.", "year": "2021", "doi": "10.1103/PRXQuantum.2.040326"},
    "Lowe2021vnCDR": {"key": "Lowe2021vnCDR", "title": "Unified approach to data-driven quantum error mitigation", "authors": "Lowe et al.", "year": "2021", "doi": "10.1103/PhysRevResearch.3.033098"},
    "McClean2017QSE": {"key": "McClean2017QSE", "title": "Hybrid quantum-classical hierarchy for mitigation of decoherence and determination of excited states", "authors": "McClean et al.", "year": "2017", "doi": "10.1103/PhysRevA.95.042308"},
    "White1992DMRG": {"key": "White1992DMRG", "title": "Density matrix formulation for quantum renormalization groups", "authors": "White", "year": "1992", "doi": "10.1103/PhysRevLett.69.2863"},
    "Bravyi2024": {"key": "Bravyi2024", "title": "High-threshold and low-overhead fault-tolerant quantum memory", "authors": "Bravyi et al.", "year": "2024", "doi": "10.1038/s41586-024-07107-7"},
    "Temme2017ZNE": {"key": "Temme2017ZNE", "title": "Error Mitigation for Short-Depth Quantum Circuits", "authors": "Temme, Bravyi, Gambetta", "year": "2017", "doi": "10.1103/PhysRevLett.119.180509"},
    "Li2017ZNE": {"key": "Li2017ZNE", "title": "Efficient Variational Quantum Simulator Incorporating Active Error Minimization", "authors": "Li, Benjamin", "year": "2017", "doi": "10.1103/PhysRevX.7.021050"},
    "Farhi2014QAOA": {"key": "Farhi2014QAOA", "title": "A Quantum Approximate Optimization Algorithm", "authors": "Farhi, Goldstone, Gutmann", "year": "2014", "doi": "10.48550/arXiv.1411.4028"},
    "Gidney2021Stim": {"key": "Gidney2021Stim", "title": "Stim: a fast stabilizer circuit simulator", "authors": "Gidney", "year": "2021", "doi": "10.22331/q-2021-07-06-497"},
    "Huangfu2018HiGHS": {"key": "Huangfu2018HiGHS", "title": "Parallelizing the dual revised simplex method", "authors": "Huangfu, Hall", "year": "2018", "doi": "10.1007/s12532-017-0130-5"},
    "JavadiAbhari2024Qiskit": {"key": "JavadiAbhari2024Qiskit", "title": "Quantum computing with Qiskit", "authors": "Javadi-Abhari et al.", "year": "2024", "doi": "10.48550/arXiv.2405.08810"},
}


def normalize_doi(raw: str) -> str:
    s = str(raw or "").strip().lower()
    for pref in ("https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:"):
        if s.startswith(pref):
            s = s[len(pref):]
    return s.strip("/. ")


CANONICAL_BY_DOI: Dict[str, str] = {
    normalize_doi(meta["doi"]): key
    for key, meta in CANONICAL_CITATION_METADATA.items()
    if meta.get("doi")
}


def _to_float_or_none(val: Any) -> Optional[float]:
    if val is None or isinstance(val, bool):
        return None
    try:
        f = float(val)
        return f if (f == f and abs(f) != float("inf")) else None
    except (TypeError, ValueError):
        return None


def qec_ler_display(ler: Any, shots: Any) -> str:
    """Format a QEC memory logical error rate for honest zero-error handling.

    A zero-error finite-shot run must not be printed as the measured-looking
    value ``0.0000``: report the 95% Rule-of-Three upper bound and zero count
    (``< 0.0060 (0/500, 95% CL)``) instead.
    """
    if ler is None:
        return "--"
    try:
        lf = float(ler)
        li = int(shots or 0)
    except (TypeError, ValueError):
        return str(ler)
    if lf <= 0.0 and li > 0:
        return f"< {3.0 / li:.4f} (0/{li}, 95% CL)"
    return f"{lf:.4f}"


def qec_ler_latex(ler: Any, shots: Any) -> str:
    """LaTeX-safe QEC LER display (escapes the Rule-of-Three upper-bound sign)."""
    return (
        qec_ler_display(ler, shots)
        .replace("<", r"\textless{}")
        .replace(">", r"\textgreater{}")
        .replace("%", r"\%")
    )


def normalize_energy_delta(r: Dict[str, Any]) -> Tuple[Optional[float], Optional[float], Optional[float], str]:
    """Single source of truth for (measured_value, anchor_value, delta_value, unit)
    shared across Table 1, Table 4, Figure 1, and supplement datasheets (AUD-02).

    Returns:
      - molecular chemistry kinds (vqe, reaction, excited_state, geometry_optimization, pes):
        delta in ``mHa`` (always multiplied by 1000 from Hartree)
      - dimensionless spin/lattice/DMRG models (thermodynamic_limit, spin_chain, lattice_dynamics):
        delta in ``J/site`` or ``J`` (NEVER labeled mHa)
    """
    kind_l = str(r.get("kind") or "").lower().strip()

    if kind_l == "thermodynamic_limit":
        e = _to_float_or_none(r.get("energy_per_site"))
        anc = _to_float_or_none(r.get("exact_energy_per_site"))
        finite_list = r.get("finite_size")
        if e is None and isinstance(finite_list, list) and finite_list and isinstance(finite_list[-1], dict):
            e = _to_float_or_none(finite_list[-1].get("energy_per_site"))
        tl_block = r.get("thermodynamic_limit")
        if anc is None and isinstance(tl_block, dict):
            anc = _to_float_or_none(tl_block.get("energy_per_site"))
        if e is None:
            e = _to_float_or_none(r.get("energy"))
        if anc is None:
            anc = _to_float_or_none(extract_anchor_energy(r))
        if e is not None and anc is not None:
            return e, anc, abs(e - anc), "J/site"
        raw_d = _to_float_or_none(r.get("delta"))
        return e, anc, (abs(raw_d) if raw_d is not None else None), "J/site"

    if kind_l in ("spin_chain", "spin_chain_hardware", "lattice_dynamics"):
        e = _to_float_or_none(r.get("energy"))
        if e is None:
            e = _to_float_or_none(r.get("energy_initial"))
        anc = _to_float_or_none(r.get("energy_exact"))
        if anc is None:
            anc = _to_float_or_none(r.get("exact_energy"))
        if e is not None and anc is not None:
            return e, anc, abs(e - anc), "J"
        raw_d = _to_float_or_none(r.get("delta"))
        return e, anc, (abs(raw_d) if raw_d is not None else None), "J"

    if kind_l in ("reaction", "reaction_energy"):
        e = _to_float_or_none(r.get("reaction_energy"))
        if e is None:
            e = _to_float_or_none(r.get("energy"))
        anc = _to_float_or_none(r.get("reaction_energy_exact"))
        if anc is None:
            anc = _to_float_or_none(extract_anchor_energy(r))
        dm = _to_float_or_none(r.get("delta_mha"))
        if dm is None:
            if e is not None and anc is not None:
                dm = abs(e - anc) * 1000.0
            else:
                raw_d = _to_float_or_none(r.get("delta"))
                if raw_d is not None:
                    dm = abs(raw_d) * 1000.0
        return e, anc, (abs(dm) if dm is not None else None), "mHa"

    if kind_l == "excited_state":
        # Prefer excitation gap (S1 - S0) when available so excited-state rows
        # report the actual excited-state benchmark rather than duplicating S0.
        gap = _to_float_or_none(r.get("gap"))
        if gap is None:
            gap = _to_float_or_none(r.get("excitation_energy"))
        exact_gap = _to_float_or_none(r.get("gap_exact"))
        if exact_gap is None:
            exact_gap = _to_float_or_none(r.get("exact_gap"))
        if exact_gap is None:
            exact_gap = _to_float_or_none(r.get("exact_excitation_energy"))
        if gap is not None and exact_gap is not None:
            dm = _to_float_or_none(r.get("gap_delta_mha"))
            if dm is None:
                dm = abs(gap - exact_gap) * 1000.0
            return gap, exact_gap, abs(dm), "mHa"
        e = _to_float_or_none(r.get("excited_energy"))
        anc = _to_float_or_none(r.get("excited_energy_exact"))
        if anc is None:
            anc = _to_float_or_none(r.get("exact_excited_energy"))
        if e is None or anc is None:
            e = _to_float_or_none(r.get("energy", r.get("ground_energy")))
            anc = _to_float_or_none(extract_anchor_energy(r))
        dm = _to_float_or_none(r.get("delta_mha"))
        if dm is None and e is not None and anc is not None:
            dm = abs(e - anc) * 1000.0
        return e, anc, (abs(dm) if dm is not None else None), "mHa"

    # Default molecular chemistry (vqe, geometry_optimization, pes, qem, vqe_repeats)
    e = _to_float_or_none(r.get("energy"))
    if e is None:
        e = _to_float_or_none(r.get("mitigated_energy"))
    if e is None:
        e = _to_float_or_none(r.get("ground_energy"))
    if e is None:
        e = _to_float_or_none(r.get("ground_state_energy"))
    anc = _to_float_or_none(extract_anchor_energy(r))
    dm = _to_float_or_none(r.get("delta_mha"))
    if dm is None:
        if e is not None and anc is not None:
            dm = abs(e - anc) * 1000.0
        else:
            raw_d = _to_float_or_none(r.get("delta"))
            if raw_d is not None:
                dm = abs(raw_d) * 1000.0
    return e, anc, (abs(dm) if dm is not None else None), "mHa"


def canonical_citations_for_campaign(rows: List[Dict[str, Any]]) -> List[Dict[str, str]]:
    """Select DOI-backed canonical peer-reviewed citations matching the campaign kinds (G5)."""
    keys: list[str] = []
    kinds = {str(r.get("kind") or "").lower() for r in rows if isinstance(r, dict)}
    mit_methods = {
        str(r.get("mitigation_method") or (r.get("mitigation", {}).get("method") if isinstance(r.get("mitigation"), dict) else "") or "").upper()
        for r in rows if isinstance(r, dict)
    }
    if any(k in kind for kind in kinds for k in ("vqe", "pes", "excited", "geometry", "reaction")):
        keys.extend(["Peruzzo2014", "OMalley2016", "Kandala2017", "Kandala2019", "Sun2018PySCF", "JavadiAbhari2024Qiskit"])
    if "ZNE" in mit_methods or any(bool(r.get("mitigated")) and not mit_methods for r in rows if isinstance(r, dict)):
        keys.extend(["Kandala2019", "Temme2017ZNE", "Li2017ZNE"])
    if "CDR" in mit_methods:
        keys.extend(["Czarnik2021CDR", "BonetMonroig2018"])
    if "VNCDR" in mit_methods:
        keys.extend(["Lowe2021vnCDR", "Czarnik2021CDR", "BonetMonroig2018"])
    if "VD" in mit_methods:
        keys.extend(["Huggins2021VD", "Koczor2021VD", "Nation2021M3"])
    if "EV" in mit_methods:
        keys.extend(["OBrien2021EV", "Nation2021M3"])
    if "PEA" in mit_methods or "PEC" in mit_methods:
        keys.extend(["vandenBerg2023PEC", "Kim2023"])
    if "SQD" in mit_methods:
        keys.extend(["RobledoMoreno2024SQD", "Nation2021M3"])
    if "QSE" in mit_methods:
        keys.extend(["McClean2017QSE"])
    if any(
        isinstance(r, dict) and isinstance(r.get("readout_mitigation"), dict)
        and str(r["readout_mitigation"].get("method") or "").lower() == "m3_matrix_free"
        for r in rows
    ):
        keys.append("Nation2021M3")
    if any("qaoa" in kind for kind in kinds):
        keys.extend(["Farhi2014QAOA", "Zhou2020QAOA", "Harrigan2021"])
    if any(k in kind for kind in kinds for k in ("spin_chain", "tfim", "lattice")):
        keys.extend(["Pfeuty1970", "Kim2023"])
    if any("thermodynamic" in kind or "dmrg" in kind for kind in kinds):
        keys.extend(["White1992DMRG", "Pfeuty1970"])
    if any(k in kind for kind in kinds for k in ("qec", "codesign")):
        keys.extend(["Steane1996", "Bravyi2024", "BravyiKitaev2005", "Gidney2021Stim", "Huangfu2018HiGHS"])
    seen: set[str] = set()
    out: List[Dict[str, str]] = []
    for k in keys:
        if k not in seen and k in CANONICAL_CITATION_METADATA:
            seen.add(k)
            out.append(dict(CANONICAL_CITATION_METADATA[k]))
    return out


def _breakable_path(path: str) -> str:
    """Render a literal path in ``\\texttt`` with break points after / and _."""
    escaped = path.replace("_", r"\_\allowbreak ").replace("/", r"/\allowbreak ")
    return rf"\texttt{{{escaped}}}"


def format_pes_scan_label(r: Dict[str, Any]) -> Optional[str]:
    """Shared PES target label derived from the scan range/points, never a default geometry."""
    kind_l = str(r.get("kind") or "").lower().strip()
    if kind_l not in ("pes", "hardware_pes"):
        return None
    mol = str(r.get("molecule_label") or r.get("label") or r.get("molecule") or "PES").strip() or "PES"
    pts = [p for p in (r.get("points") or []) if isinstance(p, dict)]
    dists: List[float] = []
    for p in pts:
        v = p.get("bond_distance")
        if v is not None:
            try:
                dists.append(float(v))
            except (TypeError, ValueError):
                pass
    if not dists:
        for key in ("r_min", "r_max"):
            v = r.get(key)
            if v is not None:
                try:
                    dists.append(float(v))
                except (TypeError, ValueError):
                    pass
    if not dists and r.get("bond_distance") is not None:
        try:
            dists.append(float(r["bond_distance"]))
        except (TypeError, ValueError):
            pass
    if dists:
        lo, hi = min(dists), max(dists)
        n_pts = len(pts) if pts else len(dists)
        return f"{mol} PES ({lo:.3f} to {hi:.3f} A, {n_pts} pts)"
    return None


def _format_qec_target_label(r: Dict[str, Any]) -> str:
    """Format a QEC or model target without duplicate [[n,k,d]] suffixes or mid-token slicing (RT-05)."""
    kind_l = str(r.get("kind") or "").lower()
    is_qec = kind_l.startswith("qec_")
    pes_label = format_pes_scan_label(r)
    if pes_label:
        return latex_escape(pes_label)
    tgt_s = str(r.get("code_name") or r.get("molecule") or r.get("model") or r.get("kind") or "--").strip()
    if r.get("bond_distance") is not None:
        tgt_s += f" R={float(r['bond_distance']):.3f}"
    elif not is_qec and r.get("n_sites") is not None:
        tgt_s += f" n={int(r['n_sites'])}"
    elif is_qec and r.get("n") is not None and "[[" not in tgt_s:
        d_val = r.get("d")
        if isinstance(d_val, (int, float)) and int(d_val) > 0:
            tgt_s += f" [[{int(r['n'])},{int(r.get('k') or 0)},{int(d_val)}]]"
    escaped = latex_escape(tgt_s).replace(r"\_", r"\_\allowbreak ")
    return re.sub(
        r"([A-Za-z])\\textasciicircum\{\}(\d+)",
        lambda m: "\\ensuremath{" + m.group(1) + "^{" + m.group(2) + "}}",
        escaped,
    )


def build_experiment_datasheet_section(rows: List[Dict[str, Any]]) -> str:
    """Render Appendix B: Experiment Datasheet from settled campaign rows."""
    if not rows:
        return (
            "No settled experiment rows are present in this campaign projection. "
            f"The machine-readable datasheet ({_breakable_path('supplement/datasheet.json')}) is empty."
        )
    shown_rows = rows[:48]
    has_twoq = any(r.get("two_qubit_gate_count") is not None for r in shown_rows)
    has_usage = any(r.get("usage_seconds") is not None for r in shown_rows)
    has_circuit_sha = any(bool(str(r.get("circuit_sha256") or "").strip()) for r in shown_rows)
    has_counts_sha = any(bool(str(r.get("counts_sha256") or "").strip()) for r in shown_rows)

    col_spec = "@{}l>{\\raggedright\\arraybackslash}Xrr"
    headers = ["Job", "Backend", "Seed", "Shots"]
    if has_twoq:
        col_spec += "r"
        headers.append("2Q Gates")
    if has_usage:
        col_spec += "r"
        headers.append("Usage (s)")
    if has_circuit_sha:
        col_spec += "l"
        headers.append("Circuit SHA")
    if has_counts_sha:
        col_spec += "l"
        headers.append("Counts SHA")
    col_spec += "@{}"

    lines = [
        "Every settled experiment row below is bound to its immutable ledger record and "
        f"archived in {_breakable_path('supplement/datasheet.json')} and {_breakable_path('supplement/jobs.csv')}. "
        f"Hardware jobs carry OpenQASM sources in {_breakable_path('supplement/qasm/<job_id>.qasm')} "
        f"and measurement histograms in {_breakable_path('supplement/counts/<job_id>.json')} when "
        "shot-level counts are emitted.",
        "",
        r"\begin{table*}[htbp]",
        r"\centering\scriptsize",
        r"\setlength{\tabcolsep}{3.5pt}",
        rf"\begin{{tabularx}}{{\linewidth}}{{{col_spec}}}",
        r"\toprule",
        " & ".join(headers) + r" \\",
        r"\midrule",
    ]
    from manuscript_ops import _infer_row_backend
    for r in shown_rows:
        jid = rf"\texttt{{{latex_escape(short_job_id(str(r.get('job_id') or '--')))}}}"
        be = latex_escape(_infer_row_backend(r))
        kind_l = str(r.get("kind") or "").lower().strip()
        is_deterministic_milp = kind_l in ("qec_code_eval", "qec_distance")
        seed_s = "--" if is_deterministic_milp else (str(int(r["seed"])) if r.get("seed") is not None else "--")
        shots_s = "--" if is_deterministic_milp else (str(int(r["shots"])) if r.get("shots") is not None else "--")
        cells = [jid, be, seed_s, shots_s]
        if has_twoq:
            twoq = r.get("two_qubit_gate_count")
            if twoq is None:
                twoq = r.get("two_qubit_gates")
            cells.append(str(int(twoq)) if twoq is not None else "--")
        if has_usage:
            cells.append(fmt_num(r.get("usage_seconds"), 2) if r.get("usage_seconds") is not None else "--")
        if has_circuit_sha:
            ch = str(r.get("circuit_sha256") or "")
            cells.append(rf"\texttt{{{latex_escape(ch[:12])}}}" if ch else "--")
        if has_counts_sha:
            cth = str(r.get("counts_sha256") or "")
            cells.append(rf"\texttt{{{latex_escape(cth[:12])}}}" if cth else "--")
        lines.append(" & ".join(cells) + r" \\")
    if len(rows) > 48:
        lines.append(
            rf"\multicolumn{{{len(headers)}}}{{l}}{{\textit{{Showing first 48 of {len(rows)} rows; "
            rf"complete record in {_breakable_path('supplement/datasheet.json')}.}}}} \\"
        )
    lines.extend([
        r"\bottomrule",
        r"\end{tabularx}",
        r"\caption{Experiment Datasheet summary (seeds, shots, and recorded hardware/checksum provenance; omitted columns had no populated values in this campaign).}",
        r"\label{tab:experiment-datasheet}",
        r"\end{table*}",
    ])

    # R4: Hardware layout & per-qubit calibration summary when physical layout or calibration exists
    hw_cal_rows = [
        r for r in rows
        if bool(r.get("hardware")) and (r.get("layout") or r.get("used_qubits") or isinstance(r.get("calibration"), dict))
    ]
    if hw_cal_rows:
        lines.extend([
            "",
            r"\FloatBarrier",
            r"\subsection*{Hardware Layout and Calibration Provenance}",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}ll>{\raggedright\arraybackslash}Xlrrr@{}}",
            r"\toprule",
            r"Job & Backend & Qubits & T1/T2 (us) & RO Err & 2Q Err & Snapshot \\",
            r"\midrule",
        ])
        for r in hw_cal_rows[:24]:
            jid = rf"\texttt{{{latex_escape(short_job_id(str(r.get('job_id') or '--')))}}}"
            be = latex_escape(str(r.get("backend") or "--"))
            used = r.get("used_qubits") or r.get("layout")
            if isinstance(used, list) and used:
                q_s = latex_escape(",".join(str(x) for x in used[:10]) + ("..." if len(used) > 10 else ""))
            elif isinstance(used, dict) and used:
                q_s = latex_escape(",".join(str(v) for v in list(used.values())[:10]))
            else:
                q_s = "device-default"
            cal = r.get("calibration") if isinstance(r.get("calibration"), dict) else {}
            snap = latex_escape(str(cal.get("snapshot_id") or r.get("calibration_snapshot_id") or "--")[:16])
            e2q = cal.get("median_two_qubit_error", cal.get("median_2q_error", cal.get("two_qubit_error")))
            ero = cal.get("median_readout_error", cal.get("readout_error"))
            uqc = r.get("used_qubit_calibration") if isinstance(r.get("used_qubit_calibration"), dict) else {}
            t1s, t2s, ros = [], [], []
            for v in uqc.values():
                if not isinstance(v, dict):
                    continue
                if v.get("t1_us") is not None:
                    t1s.append(float(v["t1_us"]))
                if v.get("t2_us") is not None:
                    t2s.append(float(v["t2_us"]))
                if v.get("readout_error") is not None:
                    ros.append(float(v["readout_error"]))
            if t1s or t2s:
                t12_s = (f"{min(t1s):.0f}-{max(t1s):.0f}/{min(t2s):.0f}-{max(t2s):.0f}"
                         if t1s and t2s else "--")
                ro_s = f"$\\le${max(ros):.4f}" if ros else fmt_num(ero, 5)
            else:
                t1d, t2d = cal.get("t1_us"), cal.get("t2_us")
                t12_s = (f"{float(t1d):.0f}/{float(t2d):.0f} (device)"
                         if t1d is not None and t2d is not None else "--")
                ro_s = fmt_num(ero, 5)
            lines.append(f"{jid} & {be} & {q_s} & {t12_s} & {ro_s} & {fmt_num(e2q, 5)} & {snap} \\\\")
        lines.extend([
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Hardware layout, used physical qubits, and calibration snapshot mapping. T1/T2 and readout are per used qubit when the snapshot captured them; otherwise device medians are marked (device).}",
            r"\label{tab:hw-calibration}",
            r"\end{table*}",
        ])

    # R5: Classical reference & solver settings table (per-molecule / DMRG / QEC parameters)
    classical_rows = [
        r for r in rows
        if r.get("molecule") or r.get("basis") or r.get("active_space") or r.get("max_bond_dim") or r.get("bond_dim")
        or str(r.get("kind") or "").lower().startswith("qec_")
    ]
    if classical_rows:
        lines.extend([
            "",
            r"\FloatBarrier",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}Xl@{}}",
            r"\toprule",
            r"Job & Target / Model & Basis / Decoder & Space / Parameters & Depth / Shots \\",
            r"\midrule",
        ])
        for r in classical_rows[:24]:
            jid = rf"\texttt{{{latex_escape(short_job_id(str(r.get('job_id') or '--')))}}}"
            kind_l = str(r.get("kind") or "").lower()
            is_qec = kind_l.startswith("qec_")
            tgt = _format_qec_target_label(r)
            if is_qec:
                dec = str(r.get("decoder") or "stabilizer")
                pbasis = str(r.get("basis") or "").upper()
                basis = latex_escape(f"{dec} ({pbasis})" if pbasis in ("X", "Z", "XZ") else dec)
                p_phys = r.get("p_physical")
                space_s = f"p={float(p_phys):.4g}" if p_phys is not None else "algebraic CSS"
            else:
                basis = latex_escape(str(r.get("basis") or r.get("optimizer") or "--"))
                asp = r.get("active_space")
                bdim = r.get("max_bond_dim", r.get("bond_dim"))
                if asp is not None:
                    space_s = latex_escape(str(asp))
                elif bdim is not None:
                    space_s = f"bond={int(bdim)}"
                else:
                    space_s = "full-space"
            ls = f"L={r['layers']}" if r.get("layers") is not None else (
                f"r={r['rounds']}" if r.get("rounds") is not None else "--"
            )
            sh = f"{int(r['shots'])} sh" if r.get("shots") is not None else "--"
            lines.append(f"{jid} & {tgt} & {basis} & {space_s} & {ls} / {sh} \\\\")
        lines.extend([
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Classical Reference and Solver Settings: classical anchor, QEC decoder, and solver configuration per settled job (software lock hash archived in \texttt{supplement/environment.json}).}",
            r"\label{tab:solver-settings}",
            r"\end{table*}",
        ])
    return "\n".join(lines)


def build_zne_and_uncertainty_section(rows: List[Dict[str, Any]]) -> str:
    """Render Phase 4 + R2/R3 uncertainty, QAOA ratio CI, QEC Wilson CI, and QEM audit table."""
    relevant = [
        r for r in rows
        if bool(r.get("mitigated"))
        or r.get("ci95_mha") is not None
        or r.get("raw_energy") is not None
        or r.get("delta_mha") is not None
        or r.get("delta") is not None
        or r.get("approximation_ratio") is not None
        or r.get("ler") is not None
    ]
    if not relevant:
        return ""
    relevant.sort(key=lambda r: (
        0 if bool(r.get("hardware")) else 1,
        0 if (r.get("ci95_mha") is not None or r.get("ratio_ci95") is not None or r.get("ci_low") is not None) else 1,
    ))
    lines = [
        "Table~\\ref{tab:uncertainty-audit} reports every energy discrepancy $\\Delta$ (in mHa for molecular "
        "chemistry or $J$ / $J/\\text{site}$ for dimensionless lattice models), "
        "QAOA approximation ratio, and QEC logical error rate (LER) alongside its recorded statistical "
        "confidence interval (95\\% CI for energies/ratios; Wilson score interval for QEC memory shots). "
        "Entries without a retained shot-level interval are explicitly tagged \\texttt{point estimate} "
        "and must not be read as statistically separated claims.",
    ]
    chunk_size = 28
    total_chunks = (len(relevant) + chunk_size - 1) // chunk_size
    for part_idx in range(total_chunks):
        chunk = relevant[part_idx * chunk_size:(part_idx + 1) * chunk_size]
        lines.extend([
            "",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}Xlrr>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X@{}}",
            r"\toprule",
            r"Job & Experiment & Mode & Value & Reference & Metric (Unit) & Interval / Status \\",
            r"\midrule",
        ])
        for r in chunk:
            jid = rf"\texttt{{{latex_escape(short_job_id(str(r.get('job_id') or '--')))}}}"
            kind_raw = str(r.get("kind") or "--")
            kind = latex_escape(kind_raw.replace("_", " "))
            mit_obj = r.get("mitigation") if isinstance(r.get("mitigation"), dict) else {}
            mit_name = latex_escape(str(r.get("mitigation_method") or mit_obj.get("method") or "").upper())
            if bool(r.get("mitigated")):
                mode = f"{mit_name} mitigated" if mit_name else "QEM mitigated"
            else:
                mode = "hardware" if bool(r.get("hardware")) else "simulator"
            cstatus = str(r.get("counts_status") or "")
            if r.get("ler") is not None:
                ler = float(r["ler"])
                shots = int(r.get("shots") or 0)
                zero_error = ler <= 0.0 and shots > 0
                ci_lo = r.get("ci_low")
                ci_hi = r.get("ci_high")
                if zero_error:
                    ci_s = f"0/{shots} logical errors, Rule-of-Three 95\\% upper bound"
                elif ci_lo is not None and ci_hi is not None:
                    ci_s = f"[{float(ci_lo):.4f}, {float(ci_hi):.4f}] (Wilson CI)"
                else:
                    ci_s = r"\texttt{point estimate}"
                ref_s = latex_escape(str(r.get("code_name") or r.get("best_schedule") or "QEC"))
                lines.append(
                    f"{jid} & {kind} & {mode} & {qec_ler_latex(ler, shots)} & {ref_s} & LER & {ci_s} \\\\"
                )
                continue
            if r.get("approximation_ratio") is not None:
                ratio = float(r["approximation_ratio"])
                interval = r.get("ratio_ci95")
                if isinstance(interval, (list, tuple)) and len(interval) == 2:
                    ci_s = f"[{float(interval[0]):.3f}, {float(interval[1]):.3f}] (95\\% CI)"
                else:
                    ci_s = r"\texttt{point estimate}"
                mc = r.get("measured_cut")
                if mc is None:
                    mc = r.get("cut_value", r.get("energy"))
                oc = r.get("optimal_cut")
                lines.append(
                    f"{jid} & {kind} & {mode} & {fmt_num(mc, 3)} & {fmt_num(oc, 3)} & {ratio:.4f} ratio & {ci_s} \\\\"
                )
                continue
            e, anc, delta_val, delta_unit = normalize_energy_delta(r)
            if delta_unit == "mHa":
                ci = r.get("ci95_mha")
                if ci is not None:
                    ci_s = f"$\\pm${fmt_num(ci, 3)} mHa"
                elif cstatus == "not_retained":
                    ci_s = r"\texttt{point est. (no counts)}"
                else:
                    ci_s = r"\texttt{point estimate}"
                delta_cell = f"{fmt_num(delta_val, 3)} mHa" if delta_val is not None else "--"
            else:
                ci_dim = r.get("ci95")
                if ci_dim is not None:
                    ci_s = f"$\\pm${fmt_num(ci_dim, 4)} {latex_escape(delta_unit)}"
                elif cstatus == "not_retained":
                    ci_s = r"\texttt{point est. (no counts)}"
                else:
                    ci_s = r"\texttt{point estimate}"
                delta_cell = f"{fmt_num(delta_val, 4)} {latex_escape(delta_unit)}" if delta_val is not None else "--"
            lines.append(
                f"{jid} & {kind} & {mode} & {fmt_num(e, 6)} & {fmt_num(anc, 6)} & {delta_cell} & {ci_s} \\\\"
            )
        part_suffix = f" (Part {part_idx + 1} of {total_chunks})" if total_chunks > 1 else ""
        label_tex = r"\label{tab:uncertainty-audit}" if part_idx == 0 else rf"\label{{tab:uncertainty-audit-p{part_idx + 1}}}"
        lines.extend([
            r"\bottomrule",
            r"\end{tabularx}",
            rf"\caption{{Uncertainty, QAOA count-derived 95\% ratio CI, QEC Wilson CI, and error-mitigation (ZNE/CDR/VD) audit table{part_suffix}. Mitigated points remain explicitly separated from raw measurements.}}",
            label_tex,
            r"\end{table*}",
        ])
    ablation_rows = [
        r for r in relevant
        if isinstance(r.get("ablation_layers"), dict) and r["ablation_layers"]
    ]
    if ablation_rows:
        lines.extend([
            "",
            r"\subsection*{Same-Batch Error-Mitigation Ablation (Raw $\to$ Readout $\to$ Z2 Symmetry $\to$ CDR)}",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}Xrrr@{}}",
            r"\toprule",
            r"Job & Layer & Energy (Ha) & $|\Delta|$ (mHa) & 95\% CI (mHa) \\",
            r"\midrule",
        ])
        for r in ablation_rows[:8]:
            jid = rf"\texttt{{{latex_escape(short_job_id(str(r.get('job_id') or '--')))}}}"
            ab = r["ablation_layers"]
            for key, label in (
                ("raw_unmitigated", "Raw unmitigated"),
                ("live_readout_mitigated", "Live readout matrix"),
                ("symmetry_verified", "Z2 symmetry verified"),
                ("cdr_mitigated", "ODR CDR mitigated"),
            ):
                entry = ab.get(key)
                if not isinstance(entry, dict):
                    continue
                lines.append(
                    f"{jid} & {label} & {fmt_num(entry.get('energy'), 6)} & "
                    f"{fmt_num(entry.get('delta_mha'), 3)} & $\\pm${fmt_num(entry.get('ci95_mha'), 3)} \\\\"
                )
        lines.extend([
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Same-batch four-layer ablation computed from one hardware batch (zero extra QPU jobs for baseline comparisons).}",
            r"\label{tab:qem-ablation}",
            r"\end{table*}",
        ])
    return "\n".join(lines)


def build_data_availability_section(
    rows: List[Dict[str, Any]],
    manuscript_id: str,
    evidence: Dict[str, Any] | None = None,
) -> str:
    """Render Phase 3 Data and Code Availability statement truthfully (P-18)."""
    hw_with_qasm = sum(1 for r in rows if r.get("circuit_sha256"))
    with_counts = sum(1 for r in rows if r.get("counts_sha256"))
    qec_n = sum(1 for r in rows if str(r.get("kind") or "").lower().startswith("qec_"))
    meta = (evidence or {}).get("_scholarly") if isinstance((evidence or {}).get("_scholarly"), dict) else {}
    lic = latex_escape(str(meta.get("license") or "CC-BY-4.0 (text/figures) and Apache-2.0 (source code)"))
    artifact_bits = [
        f"{len(rows)} settled job records in {_breakable_path('supplement/datasheet.json')} and {_breakable_path('supplement/jobs.csv')}",
    ]
    if hw_with_qasm > 0:
        artifact_bits.append(f"{hw_with_qasm} circuit checksum(s) in {_breakable_path('supplement/qasm/')}")
    if with_counts > 0:
        artifact_bits.append(f"{with_counts} measurement histogram checksum(s) in {_breakable_path('supplement/counts/')}")
    if qec_n > 0:
        artifact_bits.append(f"{qec_n} QEC evaluation/simulation entries indexed in {_breakable_path('supplement/datasheet.json')}")
    artifact_summary = "; ".join(artifact_bits)
    return (
        r"\begin{sloppypar}" + "\n"
        "All experiment parameters, classical anchor specifications, and reproducibility metadata are "
        f"archived in the {_breakable_path('supplement/')} bundle accompanying the Zenodo deposit manifest "
        f"({_breakable_path('zenodo_deposit.json')}) and the RO-Crate/PROV-JSON archive "
        f"({_breakable_path('ro-crate-metadata.json')}). Specifically, this bundle archives: {artifact_summary}, "
        f"together with the deterministic software environment manifest ({_breakable_path('supplement/environment.json')}) "
        f"and completeness audit ({_breakable_path('supplement/completeness_report.json')}).\n\n"
        "Source code is publicly available at "
        "\\href{https://github.com/mainza-ai/kubona}{\\nolinkurl{https://github.com/mainza-ai/kubona}}; "
        f"licensing terms: {lic}. "
        f"To inspect or replay manuscript \\texttt{{{latex_escape(manuscript_id)}}}, fetch the "
        f"archived {_breakable_path('supplement/')} artifacts via the Kubona API or RO-Crate ZIP export and "
        "verify every file against its recorded SHA-256 digest.\n"
        r"\end{sloppypar}"
    )


def build_scholarly_declarations_section(
    evidence: Dict[str, Any],
    authors: List[str],
    structured_authors: List[Dict[str, Any]] | None = None,
) -> str:
    """Render Phase 5 Affiliations, COI, Funding, License, and CRediT statements."""
    meta = evidence.get("_scholarly") if isinstance(evidence.get("_scholarly"), dict) else {}
    affiliation = latex_escape(str(meta.get("affiliation") or "Kubona Research Lab (Open-Source Scientific Discovery Platform)"))
    corr_author = latex_escape(str(meta.get("corresponding_author") or (authors[0] if authors else "Kubona Maintainers")))
    coi = latex_escape(str(meta.get("competing_interests") or "The authors declare no competing financial or non-financial interests."))
    funding = latex_escape(str(meta.get("funding") or "This work was conducted using open-source research infrastructure with no external commercial sponsorship."))
    license_str = latex_escape(str(meta.get("license") or "Text and figures: CC-BY-4.0; software and circuits: Apache-2.0."))
    credit_lines: List[str] = []
    if structured_authors:
        for a in structured_authors:
            name = latex_escape(str(a.get("name") or ""))
            roles = [latex_escape(str(r)) for r in (a.get("credit_roles") or []) if str(r).strip()]
            orcid = str(a.get("orcid") or "").strip()
            tag = f"{name} (ORCID: \\texttt{{{latex_escape(orcid)}}})" if orcid else name
            if name and roles:
                credit_lines.append(f"{tag}: {', '.join(roles)}")
    credit = (
        "; ".join(credit_lines) + "."
        if credit_lines
        else latex_escape(
            str(
                meta.get("credit_statement")
                or "Conceptualization, Methodology, Software, Validation, Formal Analysis, Data Curation, and Writing: recorded in the accompanying RO-Crate CRediT manifest."
            )
        )
    )
    return (
        r"\begin{itemize}" + "\n"
        + rf"\item \textbf{{Affiliations \& Corresponding Author:}} {affiliation}. Correspondence: {corr_author}." + "\n"
        + rf"\item \textbf{{License:}} {license_str}" + "\n"
        + rf"\item \textbf{{Competing Interests:}} {coi}" + "\n"
        + rf"\item \textbf{{Funding:}} {funding}" + "\n"
        + rf"\item \textbf{{Author Contributions (CRediT):}} {credit}" + "\n"
        + r"\end{itemize}"
    )
